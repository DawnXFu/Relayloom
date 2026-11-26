"""Regression: a timed-out owned backend must release its lock before retry.

Uses only a fresh synthetic product root; accepts a frozen portable directory.
"""
from pathlib import Path
import argparse
import hashlib
import json
import os
import subprocess
import tempfile
import time

parser = argparse.ArgumentParser()
parser.add_argument('package', type=Path)
args = parser.parse_args()
fixture = Path(tempfile.mkdtemp(prefix='pc-timeout-'))
env = {**os.environ, 'PC_EXPERIMENT_DATA_DIR': str(fixture),
       'PC_EXPERIMENT_RUN_KIND': 'owner-crash:timeout',
       'PC_EXPERIMENT_READY_TIMEOUT_MS': '1',
       'PC_EXPERIMENT_STARTUP_RETRY_MS': '60000'}
child = subprocess.Popen([str(args.package / 'ProxyConverter.exe'), '--pc-experiment=1'],
                         env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
try:
    log = fixture / 'logs/main.log'
    for _ in range(300):
        if log.exists() and 'BACKEND_START_TIMEOUT' in log.read_text(encoding='utf-8'):
            break
        assert child.poll() is None, 'App exited before timeout evidence'
        time.sleep(.1)
    else:
        raise AssertionError('No startup timeout observed')
    time.sleep(2)
    probe = subprocess.run([str(args.package / 'resources/app/backend/proxy-converter-backend.exe'),
                            '--probe-lock', str(fixture / 'data')],
                           capture_output=True, text=True, timeout=10, check=True)
    result = {'timeout_observed': True, 'lock_after_timeout': probe.stdout.strip()}
    print(json.dumps(result), flush=True)
    assert result['lock_after_timeout'] == 'LOCK_FREE', 'Timed-out backend still owns data lock'
    result.update({'status': 'pass', 'scope': 'local frozen startup timeout injection',
                   'build_manifest_sha256': hashlib.sha256((args.package / 'BUILD-MANIFEST.json').read_bytes()).hexdigest(),
                   'package_files_manifest_sha256': hashlib.sha256((args.package / 'FILES-SHA256.json').read_bytes()).hexdigest()})
    evidence = Path(__file__).resolve().parents[1] / 'evidence/startup-timeout-report.json'
    evidence.write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
finally:
    if child.poll() is None:
        child.kill()
    child.wait(timeout=10)
