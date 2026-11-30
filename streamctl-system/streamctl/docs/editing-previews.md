# Editing previews on the GPU worker

Preparing media queues a durable `production_proxy_jobs` entry. The same GPU
dispatcher handles previews, normalization and renders, with only one active job.
An active job is never preempted. When idle, the worker takes a preview first,
then normalization, then a render; previews are FIFO. Continuous preview arrivals
can delay the other queues.

The controller resolves source chunks and stages an embedded Python runner over
SSH. The worker downloads the chunks from Spaces, concatenates their timelines,
encodes 480p H.264 with `h264_nvenc` and optional AAC audio, and uploads the MP4
followed by its versioned metadata. The metadata is the ready marker. Source
paths, output paths and metadata remain compatible with existing editing cuts.
For 8-bit 4:2:0 H.264/HEVC sources, NVDEC decodes directly to CUDA frames,
`scale_cuda` resizes them on the GPU, and NVENC encodes without downloading frames
to the CPU. Bicubic resizing and a separate output frame pool avoid retaining
all decoder surfaces. Other source formats (including 10-bit and 4:2:2 camera
footage) retain CPU decoding/scaling with NVENC encoding for compatibility with
the worker's FFmpeg. A sequence uses CUDA only if every chunk is eligible.
The progress stage and metadata's `videoProcessing` field distinguish these
paths. Audio remains on the CPU; there is no software video encoder fallback.

Requirements: the existing worker's rclone configuration, Python 3, ffprobe, and
ffmpeg with working NVENC, CUDA decoding and `scale_cuda` support. New managed workers install Python 3 during
setup. The runner is staged per attempt, so existing workers do not need a new
image, provided those tools are already installed. No new API credentials are
needed. The existing RunPod automatic provisioning policy also applies when
previews are the only queued work. Other workers use the existing Create GPU or
external-host setup. Do not create a separate worker for previews.

The Worker page reports download, GPU encoding and upload progress, with logs
and failed-job requeue controls. A queued or running preview keeps a managed
worker from being automatically destroyed. Worker execution retains the existing
48-hour limit.

## Deploying with existing work

Finished previews are reused. Queued preparation jobs automatically use the GPU
after deployment. An interrupted legacy CPU preparation is requeued and restarts
from the source; partial CPU encoding cannot be resumed. GPU attempts persist
their worker host and unique unit name and are reconciled after controller
restarts instead of being blindly requeued. A confirmed missing managed worker
requeues its work. An SSH outage leaves it running until state can be checked.
Late results from previous attempts cannot change the current attempt's state.

Deploying this code restarts streamctl, so let a nearly finished CPU preparation
finish first if its progress is worth preserving. Ensure the worker has enough
scratch disk for all source chunks plus the preview, as with the previous CPU
implementation. Transferring footage and decoding can still limit total speed.

## Waveforms, transcripts and ad cues

New previews publish `<proxy stem>.analysis.v1.json` during preparation. This
source-clock artifact contains a bounded RMS envelope (20 ms bins for ordinary
recordings, at most one million bins), low-energy pauses, and a word-timed
transcript. Silent videos publish an explicit `no-audio` status. The proxy
metadata remains the ready marker and is uploaded last. Older previews are
backfilled on the same durable worker queue when opened; analysis availability
does not block playback or editing.

Transcription defaults to **Faster Whisper**, using the same `conf_render.transcription`
loader as conf-render on RunPod (CUDA float16) and CPU machines (int8). The
analysis default is now `large-v3`, beam size 5, batch size 8, with word timestamps
and VAD. Previously it was `distil-large-v3` with beam size 1. This trades more
GPU memory and processing time for fuller decoding; accuracy still needs listening
checks on representative talks. This changes analysis preprocessing only, not
conf-render's final subtitle-rendering model.

The worker uses `/root/conf-render/.venv/bin/python` when available, otherwise
the invoking Python. Override it with `STREAMCTL_ANALYSIS_PYTHON`. Standalone
machines can install `faster-whisper` without conf-render. macOS uses Faster
Whisper CPU int8 by default; explicitly set `STREAMCTL_TRANSCRIPTION_ENGINE=mlx`
and install `mlx-whisper` for Apple Silicon Metal acceleration. That option defaults
to `mlx-community/whisper-large-v3-turbo`, with native MLX decoding (no beam search).

Server environment settings carried into queued workers:

| Setting | Default / purpose |
| --- | --- |
| `STREAMCTL_TRANSCRIPTION_ENGINE` | `auto` selects `faster-whisper`; explicit `mlx` is optional |
| `STREAMCTL_TRANSCRIPTION_MODEL` | `large-v3` for Faster Whisper; supports `distil-large-v3` or `large-v3-turbo` overrides |
| `STREAMCTL_TRANSCRIPTION_LANGUAGE` | Auto-detect; set `en` for known English recordings |
| `STREAMCTL_TRANSCRIPTION_BEAM_SIZE` | `5`, range 1–10 (Faster Whisper) |
| `STREAMCTL_TRANSCRIPTION_BATCH_SIZE` | `8`, range 1–32 (Faster Whisper); lower for smaller GPUs |
| `STREAMCTL_TRANSCRIPTION_PROMPT` | Short Bitcoin++ context with common Bitcoin terms |
| `STREAMCTL_TRANSCRIPTION_VOCABULARY` | Comma/newline-separated additional names and acronyms |

For standalone CLI or externally managed worker use,
`STREAMCTL_TRANSCRIPTION_VOCABULARY_FILE` reads a UTF-8 comma/newline glossary
(max 64 KiB). The combined prompt must fit within 800 characters; oversized
configuration fails explicitly. Vocabulary biases recognition without blindly
replacing recognized text. A future Bitcoin++ website feed can populate the same
vocabulary setting; automatic website synchronization is not implemented.
The artifact records the engine, model, decoding settings, prompt, and detected
language (Faster Whisper) alongside the transcript.

Model warmup/download has a five-minute limit; inference then uses the cache
offline. Complete cached transcripts remain unchanged until explicitly reanalyzed:
POST `/production/media/analyze` with the usual conference/path/sourceType and
CSRF fields, plus `force=true`. This queues analysis without reencoding the proxy.
GPU transcription needs the same CUDA libraries as conf-render; a representative
RunPod transcription smoke test remains required before rollout. Waveform
integration tests opt out of transcription with `transcribe: false`.

A subtle waveform sits behind the fine five-second ruler. A subtitle ribbon at
the bottom of the video follows word timestamps, moving horizontally from the
source clock as speech progresses through its center. An 800 ms average of the
word-center path smooths abrupt speed changes without animation lag after a
seek. Visible words are clickable and keep the current playback state. Seeking immediately
positions the ribbon at the new word. While CC is on, the ribbon stays visible
before speech, during pauses, and after the final word. It holds nearby text
and dims its speech highlight during silence. CC toggles the ribbon, and reduced-motion
users get word-centered updates without interpolation. In, Out and ad markers
appear on both scrubbers. At an ad insertion, only the gold ad marker is drawn;
the coincident split-cut In/Out lines are suppressed.

The **Transcript** button beside CC covers the full video area with a scrollable
paragraph transcript, without pausing playback. Paragraphs break only at gaps
of at least three seconds between recognized words, with no word-count or
punctuation limits. It highlights the current word;
click any word to seek while retaining playback or pause. Close it with Escape
or the close button; closing preserves the chosen video position.
The header search matches literal text without case sensitivity, including phrases
across word boundaries. All matching words are gold; the selected occurrence is
blue, with a current/total counter. Previous/next arrows wrap around the results;
Enter advances and Shift+Enter goes back. Search scrolls the transcript without
seeking or pausing the video. Clicking a word still seeks. Clearing the query
removes highlights, and changing recordings resets search.

Use **I** for In, **O** for Out, and **P** (or Place ad break) to insert an ad.
This splits the talk's source window into two adjoining cuts with an ordinary,
source-free ad segment between them. The empty segment can be saved and given
prepared video media later; selecting an ad source initially uses its full
length, and its In/Out can then be adjusted. Render creation requires media
for all ad segments and includes sourced ads in order, without applying the
talk's overlay or transcription settings to the ad.

Placing an ad within two minutes of an existing break in the same continuous
source span moves that slot and preserves any chosen ad media. Removing the ad
rejoins its adjacent talk cuts when their source/type and adjoining timestamps
still match. Edited gaps or reordered, unrelated cuts are never silently
restored or joined. Legacy cue-only cuts are loaded as split cuts and ad slots;
the table migration preserves existing source windows. Source-free regular
cuts and invalid media windows are still rejected.

## Validation

Additional analysis checks:

```
python3 -B -m unittest discover -s internal/handlers/worker -p test_analyze_media.py -v
node --test internal/handlers/tests/*.test.cjs
```

Run Go tests with `go test ./...`. With Python 3, ffmpeg and rclone on PATH:

```
python3 -B -m unittest discover -s internal/handlers/worker -p test_prepare_proxy.py -v
```

The local integration test uses real ffmpeg and rclone with a temporary local
bucket, substituting GPU processing with CPU scaling and libx264. It checks two-chunk
sources with and without audio, combined duration, frequent keyframes, seeking,
browser-compatible output, ready metadata and retry.
On an NVIDIA machine, set `STREAMCTL_TEST_GPU=1` to run the same tests with CUDA decoding/resizing and NVENC.
Before production rollout, run that GPU test and one representative source
through the queue, then verify browser seeking and a saved cut against the source.


## CUDA benchmark

On 2026-09-20, a two-minute sample of staged event footage was tested on the
L40S worker with FFmpeg 4.4.2. Alternating CPU/CUDA/CUDA/CPU preprocessing runs
averaged 7.824 seconds with CPU decoding/scaling and 5.155 seconds with CUDA,
using NVENC and the same output settings in both cases (1.52x throughput).
Output video/audio start times, duration, resolution and pixel format matched.
Another production job remained running during this test. These are short-clip
encoding measurements, not full-job times including download and upload.
