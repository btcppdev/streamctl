import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

spec=importlib.util.spec_from_file_location('analysis',Path(__file__).with_name('analyze-media.py'))
analysis=importlib.util.module_from_spec(spec)
spec.loader.exec_module(analysis)

class AnalysisTests(unittest.TestCase):
    @unittest.skipUnless(shutil.which('ffmpeg'), 'ffmpeg required')
    def test_real_audio_envelope_and_pause_share_source_clock(self):
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp)
            media=root/'audio.wav'
            subprocess.run(['ffmpeg','-v','error','-f','lavfi','-i',
                            "aevalsrc=if(between(t\\,1\\,2)\\,0\\,0.3*sin(2*PI*440*t)):s=8000:d=3",
                            str(media)],check=True)
            result=analysis.analyze(media,root,'atx22/recordings/test.mp4',3000)
            self.assertEqual(result['durationMs'],3000)
            self.assertEqual(result['transcriptStatus'],'not-requested')
            self.assertEqual(len(result['waveform']['peaks']),150)
            self.assertGreater(result['waveform']['peaks'][10],.1)
            self.assertEqual(result['waveform']['peaks'][75],0)
            self.assertTrue(any(abs(p['startMs']-1000)<=20 and abs(p['endMs']-2000)<=20 for p in result['pauses']))

    def test_suggestions_require_sentence_boundary_pause_and_transition(self):
        segments=[dict(startMs=100,endMs=1000,text='An unfinished thought'),
                  dict(startMs=2000,endMs=3000,text='Now the next part.'),
                  dict(startMs=4000,endMs=5000,text='Let us look at another topic.')]
        result=analysis.suggest(segments,[])
        self.assertEqual([s['kind'] for s in result],['in','out','ad'])
        self.assertEqual(result[-1]['atMs'],3500)

    def test_silence_does_not_become_talk_boundaries(self):
        self.assertEqual(analysis.suggest([],[]),[])

if __name__=='__main__':unittest.main()
