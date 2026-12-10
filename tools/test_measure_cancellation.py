import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest


FAKE_GO = '''#!/usr/bin/env python3
import json, os, pathlib, subprocess, sys, time
if sys.argv[1:] == ['version']:
    print('go version go1.27.5 linux/amd64')
    raise SystemExit(0)
marker = pathlib.Path(os.environ['FEDISPAN_TEST_CHILD_MARKER'])
child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(60)', marker.parent.name])
marker.write_text(json.dumps({'pids': [os.getpid(), child.pid], 'temporary_name': pathlib.Path(os.environ['TMPDIR']).name}))
time.sleep(60)
'''


@unittest.skipUnless(sys.platform.startswith('linux'), 'Linux process-group regression')
class MeasurementCancellationTest(unittest.TestCase):
    def running(self, pid):
        try:
            return Path('/proc', str(pid), 'stat').read_text().split(') ', 1)[1][0] != 'Z'
        except FileNotFoundError:
            return False

    def exercise(self, interrupt):
        with tempfile.TemporaryDirectory(prefix='fedispan-control-test-') as temporary:
            directory = Path(temporary)
            executable = directory / 'go'
            executable.write_text(FAKE_GO, encoding='utf-8')
            executable.chmod(0o700)
            marker = directory / 'owned-processes.json'
            output = directory / 'result.json'
            environment = dict(os.environ, PATH=str(directory) + os.pathsep + os.environ['PATH'],
                               TMPDIR=str(directory), FEDISPAN_TEST_CHILD_MARKER=str(marker))
            tool = Path(__file__).with_name('measure_cancellation.py')
            process = subprocess.Popen([
                sys.executable, str(tool), '--output', str(output),
                '--timeout-seconds', '1' if interrupt is None else '30',
            ], env=environment, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            evidence = None
            try:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline and not marker.exists() and process.poll() is None:
                    time.sleep(0.02)
                self.assertTrue(marker.exists(), 'benchmark child was not started')
                evidence = json.loads(marker.read_text())
                if interrupt is not None:
                    process.send_signal(interrupt)
                process.wait(timeout=10)
                self.assertNotEqual(process.returncode, 0)
                deadline = time.monotonic() + 3
                while time.monotonic() < deadline and any(self.running(pid) for pid in evidence['pids']):
                    time.sleep(0.02)
                self.assertFalse(any(self.running(pid) for pid in evidence['pids']),
                                 'owned benchmark child survived interruption')
                self.assertFalse(output.exists(), 'interrupted run saved success evidence')
                self.assertFalse((directory / evidence['temporary_name']).exists(),
                                 'interrupted run left temporary databases behind')
            finally:
                # Only kill processes carrying this invocation's unique marker.
                if evidence:
                    for pid in evidence['pids']:
                        try:
                            command = Path('/proc', str(pid), 'cmdline').read_bytes()
                            if directory.name.encode() in command and self.running(pid):
                                os.kill(pid, signal.SIGKILL)
                        except ProcessLookupError:
                            pass
                        except FileNotFoundError:
                            pass
                if process.poll() is None:
                    process.kill()
                process.wait(timeout=5)

    def test_timeout_stops_owned_group_without_success(self):
        self.exercise(None)

    def test_sigint_stops_owned_group_without_success(self):
        self.exercise(signal.SIGINT)

    def test_sigterm_stops_owned_group_without_success(self):
        self.exercise(signal.SIGTERM)


if __name__ == '__main__':
    unittest.main()
