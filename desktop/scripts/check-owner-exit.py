"""Regression: an owned launcher must exit 0 after graceful HTTP shutdown."""
from pathlib import Path
import json, os, subprocess, sys, tempfile, urllib.request

repo=Path(__file__).resolve().parents[2]
base=repo/'tmp'; base.mkdir(exist_ok=True)
with tempfile.TemporaryDirectory(prefix='owner-exit-',dir=base) as directory:
    assert Path(directory).resolve().is_relative_to(base.resolve())
    env={**os.environ,'PC_PARENT_PIPE':'1','PC_RUN_DIR':directory,'PC_RUNTIME_TOKEN':'synthetic-owner-exit-token','PC_INSTANCE_ID':'synthetic-owner-exit','PC_ALLOWED_ORIGIN':'app://desktop','PC_CONTRACT_PATH':str(repo/'contracts/openapi.yaml'),'PC_EXPERIMENT_HOLD_MS':'0','PYTHONPATH':str(repo/'backend/src')}
    child=subprocess.Popen([sys.executable,str(repo/'desktop/backend/launch.py')],stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE,env=env)
    try:
        ready=json.loads(child.stdout.readline())
        assert ready['event']=='listening',ready
        request=urllib.request.Request(f"http://127.0.0.1:{ready['port']}/desktop/v1/shutdown",data=b'',method='POST',headers={'Authorization':'Bearer '+env['PC_RUNTIME_TOKEN'],'Origin':'app://desktop'})
        opener=urllib.request.build_opener(urllib.request.ProxyHandler({}))
        with opener.open(request,timeout=5) as response: assert response.status==202
        code=child.wait(timeout=8)
        stderr=child.stderr.read().decode('utf-8','replace')
        print(json.dumps({'normal_shutdown_exit_code':code,'buffered_shutdown_fatal':'_enter_buffered_busy' in stderr}))
        assert code==0,'Graceful owner-controlled backend shutdown must exit 0'
    finally:
        if child.poll() is None: child.kill(); child.wait(timeout=5)
