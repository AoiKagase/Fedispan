"""Measure synthetic million-row cancellation on Linux without saving raw logs."""
import argparse
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time

try:
    import resource
except ImportError:
    raise SystemExit('This measurement requires a Linux runner') from None

from release_artifacts import command, source_hash


def stop_owned_group(process):
    previous_int = signal.signal(signal.SIGINT, signal.SIG_IGN)
    previous_term = signal.signal(signal.SIGTERM, signal.SIG_IGN)
    try:
        try:
            os.killpg(process.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            process.communicate(timeout=5)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            process.communicate()
    finally:
        signal.signal(signal.SIGINT, previous_int)
        signal.signal(signal.SIGTERM, previous_term)


def measure(root, output, timeout):
    if not sys.platform.startswith('linux'):
        raise ValueError('This measurement requires a Linux runner')
    if output.exists():
        raise ValueError('Existing measurement output must not be overwritten')
    if shutil.disk_usage(tempfile.gettempdir()).free < 8 * 1024 ** 3:
        raise ValueError('At least 8 GiB free temporary space is required')
    before = source_hash(root)
    revision = command(['git', 'rev-parse', 'HEAD'], cwd=root).strip()
    dirty = bool(command(['git', 'status', '--porcelain'], cwd=root).strip())
    go_version = command(['go', 'version'], cwd=root).strip()
    if not re.fullmatch(r'go version go\S+ linux/amd64', go_version):
        raise ValueError('Expected a Linux amd64 Go toolchain')
    args = ['go', 'test', './internal/store', '-run', '^$',
            '-bench', '^BenchmarkReview5Cancellation/1000000/', '-benchtime=1x',
            '-benchmem', '-timeout', str(timeout) + 's']
    with tempfile.TemporaryDirectory(prefix='fedispan-million-') as temporary:
        environment = dict(os.environ, TMPDIR=temporary, GOFLAGS='', GOWORK='off')
        started = time.monotonic()
        process = subprocess.Popen(args, cwd=root, env=environment, stdout=subprocess.PIPE,
                                   stderr=subprocess.STDOUT, text=True, start_new_session=True)
        completed = False
        try:
            raw, _ = process.communicate(timeout=timeout)
            completed = True
        except subprocess.TimeoutExpired:
            raise ValueError('Measurement timed out; partial results are not success') from None
        finally:
            if not completed:
                stop_owned_group(process)
        elapsed = time.monotonic() - started
        if process.returncode:
            raise RuntimeError('Benchmark failed; raw environment diagnostics were not saved')
        pattern = re.compile(
            r'^BenchmarkReview5Cancellation/(\d+)/([A-Za-z]+)-\d+\s+'
            r'(\d+)\s+([0-9.]+) ns/op\s+(\d+) B/op\s+(\d+) allocs/op', re.MULTILINE)
        samples = []
        for rows, operation, iterations, nanoseconds, allocated, allocations in pattern.findall(raw):
            samples.append({'rows': int(rows), 'operation': operation, 'iterations': int(iterations),
                            'seconds_per_op': float(nanoseconds) / 1e9,
                            'bytes_per_op': int(allocated), 'allocations_per_op': int(allocations)})
        expected = {'ActorDelete', 'Suspend', 'Unfollow', 'Block', 'InboxGone'}
        if (len(samples) != 5 or {row['operation'] for row in samples} != expected
                or any(row['rows'] != 1000000 or row['iterations'] != 1 for row in samples)):
            raise ValueError('Expected exactly five completed million-row samples')
        if before != source_hash(root):
            raise ValueError('Source changed during measurement')
        result = {
            'command': ' '.join(args), 'go_version': go_version,
            'source_revision': revision, 'source_dirty': dirty, 'source_sha256': before,
            'source_unchanged_during_measurement': True, 'samples': samples,
            'total_elapsed_seconds_including_setup_and_build': round(elapsed, 3),
            'child_max_rss_kib_including_build_and_setup': resource.getrusage(resource.RUSAGE_CHILDREN).ru_maxrss,
            'scope': 'Synthetic original-publication ledger; fixture setup excluded from per-op timing.',
            'limitations': ['One sample per operation, not latency percentiles.',
                            'Child peak RSS includes compilation and fixture construction.',
                            'No HTTP E2E, bulk reference Undo generation or long-duration guarantee.'],
            'exit_code': 0,
        }
    # Success evidence is only written after TemporaryDirectory cleanup succeeds.
    result['temporary_database_cleanup_succeeded'] = True
    from release_artifacts import save_json
    save_json(output, result)
    for sample in samples:
        print(json.dumps(sample), flush=True)
    print('Five million-row cancellation samples PASS; temporary databases removed.')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--timeout-seconds', type=int, default=450)
    options = parser.parse_args()
    if not 1 <= options.timeout_seconds <= 480:
        raise SystemExit('Timeout must be between 1 and 480 seconds')
    previous_term = signal.signal(signal.SIGTERM, lambda signum, frame: sys.exit(128 + signum))
    try:
        measure(Path(__file__).resolve().parents[1], options.output.resolve(), options.timeout_seconds)
    except KeyboardInterrupt:
        print('Measurement interrupted; no success evidence saved.', file=sys.stderr)
        raise SystemExit(130) from None
    except (OSError, ValueError, RuntimeError) as error:
        print('Measurement failed: ' + (str(error) if isinstance(error, (ValueError, RuntimeError))
                                       else type(error).__name__), file=sys.stderr)
        raise SystemExit(1) from None
    finally:
        signal.signal(signal.SIGTERM, previous_term)
