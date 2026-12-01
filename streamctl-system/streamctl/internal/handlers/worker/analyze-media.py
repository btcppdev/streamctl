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
        python = os.environ.get('STREAMCTL_ANALYSIS_PYTHON') or ('/root/conf-render/.venv/bin/python' if Path('/root/conf-render/.venv/bin/python').exists() else sys.executable)
        subprocess.run([python,str(Path(__file__).resolve()),'warm'],
                       check=True, timeout=300)
        status('Transcribing audio')
        output = work/'transcript.json'
        subprocess.run([python,str(Path(__file__).resolve()),'transcribe',str(media),str(output)],
                       env={**os.environ,'HF_HUB_OFFLINE':'1'},check=True,timeout=12*3600)
        transcript = json.loads(output.read_text())
        result['segments'] = transcript['segments']
        result['transcription'] = transcript['transcription']
        result['transcriptStatus'] = 'complete'
        result['suggestions'] = suggest(result['segments'],result['pauses'])
    return result


def transcription_config():
    """Portable worker/CLI settings; vocabulary biases decoding, never replaces words."""
    engine = os.environ.get('STREAMCTL_TRANSCRIPTION_ENGINE') or 'auto'
    if engine == 'auto':
        engine = 'faster-whisper'
    if engine not in ('mlx', 'faster-whisper'):
        raise ValueError('Transcription engine must be auto, mlx or faster-whisper')
    model = os.environ.get('STREAMCTL_TRANSCRIPTION_MODEL') or ('mlx-community/whisper-large-v3-turbo' if engine == 'mlx' else 'large-v3')
    beam = int(os.environ.get('STREAMCTL_TRANSCRIPTION_BEAM_SIZE') or '5')
    batch = int(os.environ.get('STREAMCTL_TRANSCRIPTION_BATCH_SIZE') or '8')
    if not 1 <= beam <= 10 or not 1 <= batch <= 32:
        raise ValueError('Beam size must be 1–10 and batch size 1–32')
    vocabulary = os.environ.get('STREAMCTL_TRANSCRIPTION_VOCABULARY', '')
    vocabulary_file = os.environ.get('STREAMCTL_TRANSCRIPTION_VOCABULARY_FILE')
    if vocabulary_file:
        path = Path(vocabulary_file)
        if path.stat().st_size > 65536:
            raise ValueError('Vocabulary file must be at most 64 KiB')
        vocabulary += '\n' + path.read_text()
    terms = list(dict.fromkeys(t.strip() for t in re.split(r'[,\n]', vocabulary) if t.strip()))
    prompt = os.environ.get('STREAMCTL_TRANSCRIPTION_PROMPT', 'Bitcoin++ conference. Bitcoin, Lightning Network, UTXO, Taproot, BIP, PSBT, Schnorr, secp256k1.')
    if terms:
        prompt += ' ' + ', '.join(terms) + '.'
    if len(prompt) > 800:
        raise ValueError('Transcription prompt and vocabulary must fit within 800 characters; use a focused glossary')
    return dict(engine=engine, model=model, language=os.environ.get('STREAMCTL_TRANSCRIPTION_LANGUAGE') or None,
                beamSize=beam, batchSize=batch, initialPrompt=prompt)


def load_runtime(config):
    if config['engine'] == 'mlx':
        from mlx_whisper.load_models import load_model
        return load_model(config['model'])
    try:
        from conf_render.transcription import load_whisper_runtime
    except ModuleNotFoundError as exc:
        if exc.name not in ('conf_render', 'conf_render.transcription'):
            raise
    else:
        return load_whisper_runtime(config['model'], print).pipeline
    # Standalone machines need only faster-whisper, without conf-render installed.
    import ctranslate2
    from faster_whisper import BatchedInferencePipeline, WhisperModel
    cuda = ctranslate2.get_cuda_device_count() > 0
    model = WhisperModel(config['model'], device='cuda' if cuda else 'cpu',
                         compute_type='float16' if cuda else 'int8')
    return BatchedInferencePipeline(model=model)


def transcribe(media, output):
    config = transcription_config()
    print(f"Transcribing with {config['engine']} / {config['model']}", flush=True)
    if config['engine'] == 'mlx':
        import mlx_whisper
        # MLX does not implement beam search; retain its native decoding.
        raw = mlx_whisper.transcribe(media, path_or_hf_repo=config['model'], word_timestamps=True,
                    language=config['language'], initial_prompt=config['initialPrompt'],
                    condition_on_previous_text=False, verbose=False)['segments']
        segments = [dict(startMs=round(s['start']*1000), endMs=round(s['end']*1000), text=s['text'].strip(),
                         noSpeechProbability=s.get('no_speech_prob', 0),
                         words=[dict(startMs=round(w['start']*1000),endMs=round(w['end']*1000),text=w['word'].strip()) for w in s.get('words',[])]) for s in raw]
        config['beamSize'] = None
        config['batchSize'] = None
    else:
        runtime = load_runtime(config)
        raw, info = runtime.transcribe(media, word_timestamps=True, vad_filter=True,
                        batch_size=config['batchSize'], beam_size=config['beamSize'], language=config['language'],
                        initial_prompt=config['initialPrompt'], condition_on_previous_text=False)
        segments = []
        for seg in raw:
            segments.append(dict(startMs=round(seg.start*1000),endMs=round(seg.end*1000),text=seg.text.strip(),
                               noSpeechProbability=seg.no_speech_prob,
                               words=[dict(startMs=round(w.start*1000),endMs=round(w.end*1000),text=w.word.strip()) for w in seg.words or []]))
            print(f'Transcribed through {seg.end:.1f}s',flush=True)
        config['language'] = info.language
    Path(output).write_text(json.dumps(dict(segments=segments, transcription=config)))


if __name__ == '__main__':
    if len(sys.argv) == 2 and sys.argv[1] == 'warm':
        load_runtime(transcription_config())
    elif len(sys.argv) == 4 and sys.argv[1] == 'transcribe':
        transcribe(sys.argv[2],sys.argv[3])
    else:
        raise SystemExit('usage: analyze-media.py warm | transcribe MEDIA OUTPUT')
