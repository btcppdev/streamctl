"""Source-clock audio envelopes, transcripts and review suggestions.

The waveform path needs only Python's stdlib and ffmpeg. Transcription uses the
existing renderer environment on the shared worker, never a separate GPU.
"""
import array
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys


def envelope(audio, duration):
    step_ms = max(20, math.ceil(duration / 1_000_000))
    samples_per_bin = step_ms * 8  # 8 kHz, signed 16-bit mono
    peaks = []
    with audio.open('rb') as stream:
        while data := stream.read(samples_per_bin * 2):
            samples = array.array('h', data)
            if sys.byteorder != 'little':
                samples.byteswap()
            peaks.append(round(math.sqrt(sum(x*x for x in samples)/len(samples))/32768, 4))
    if not peaks:
        return dict(stepMs=step_ms, peaks=[]), []
    ordered = sorted(peaks)
    floor = ordered[len(ordered)//5]
    threshold = min(.03, max(.004, floor*1.5))
    pauses, start = [], None
    for i, peak in enumerate(peaks + [1]):
        if peak < threshold:
            if start is None:
                start = i*step_ms
        elif start is not None:
            end = min(i*step_ms, duration)
            if end-start >= 500:
                pauses.append(dict(startMs=start, endMs=end))
            start = None
    return dict(stepMs=step_ms, peaks=peaks), pauses


def suggest(segments, pauses):
    """Offer review cues, not automatic trim decisions or claimed talk identities."""
    speech = [s for s in segments if s.get('text', '').strip() and s.get('noSpeechProbability', 0) < .6]
    if not speech:
        return []
    result = [dict(kind='in', atMs=speech[0]['startMs'], reason='First detected speech; review the introduction.'),
              dict(kind='out', atMs=speech[-1]['endMs'], reason='Last detected speech; review applause and the hand-off.')]
    for a, b in zip(speech, speech[1:]):
        if b['startMs']-a['endMs'] < 500:
            continue
        if not re.search(r'[.!?]["\u201d]*$', a['text'].strip()):
            continue
        transition = re.match(r'(?i)\s*(okay|all right|so\b|now\b|next\b|let(?:.s| us)|any questions)', b['text'])
        if transition:
            result.append(dict(kind='ad', atMs=(a['endMs']+b['startMs'])//2,
                               reason='Sentence ends before a pause and a possible topic transition; review before adding.'))
    return result


def analyze(media, work, source, duration, transcribe=False, status=lambda _: None):
    info = json.loads(subprocess.check_output(['ffprobe','-v','error','-select_streams','a:0',
                       '-show_entries','stream=index','-of','json',str(media)], text=True))
    result = dict(version=1, source=source, durationMs=duration, transcriptStatus='no-audio',
                  waveform=dict(stepMs=20,peaks=[]), pauses=[], segments=[], suggestions=[])
    if not info.get('streams'):
        return result
    status('Analyzing waveform')
    audio = work/'analysis.pcm'
    subprocess.run(['ffmpeg','-v','error','-nostdin','-y','-i',str(media),'-vn','-ac','1','-ar','8000',
                    '-f','s16le',str(audio)], check=True, timeout=6*3600)
    result['waveform'], result['pauses'] = envelope(audio,duration)
    result['transcriptStatus'] = 'not-requested'
    if transcribe:
        status('Preparing transcription model')
        python = os.environ.get('STREAMCTL_ANALYSIS_PYTHON','/root/conf-render/.venv/bin/python')
        subprocess.run([python,'-c',"from conf_render.transcription import load_whisper_runtime; load_whisper_runtime('distil-large-v3', print)"],
                       check=True, timeout=300)
        status('Transcribing audio')
        output = work/'transcript.json'
        subprocess.run([python,str(Path(__file__).resolve()),'transcribe',str(media),str(output)],
                       env={**os.environ,'HF_HUB_OFFLINE':'1'},check=True,timeout=12*3600)
        result['segments'] = json.loads(output.read_text())
        result['transcriptStatus'] = 'complete'
        result['suggestions'] = suggest(result['segments'],result['pauses'])
    return result


def transcribe(media, output):
    from conf_render.transcription import load_whisper_runtime
    runtime = load_whisper_runtime('distil-large-v3',print)
    segments, _ = runtime.pipeline.transcribe(media, word_timestamps=True, vad_filter=True,
                    batch_size=16, beam_size=1, condition_on_previous_text=False)
    result = []
    for seg in segments:
        result.append(dict(startMs=round(seg.start*1000),endMs=round(seg.end*1000),text=seg.text.strip(),
                           noSpeechProbability=seg.no_speech_prob,
                           words=[dict(startMs=round(w.start*1000),endMs=round(w.end*1000),text=w.word.strip()) for w in seg.words or []]))
        print(f'Transcribed through {seg.end:.1f}s',flush=True)
    Path(output).write_text(json.dumps(result))


if __name__ == '__main__':
    if len(sys.argv) != 4 or sys.argv[1] != 'transcribe':
        raise SystemExit('usage: analyze-media.py transcribe MEDIA OUTPUT')
    transcribe(sys.argv[2],sys.argv[3])
