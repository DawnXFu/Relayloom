"""Local portable verification; never presented as clean-machine acceptance."""
from pathlib import Path
import argparse, csv, ctypes, hashlib, json, os, shutil, subprocess, sys, tempfile, time

def sha(p):
 h=hashlib.sha256()
 with p.open('rb') as f:
  for b in iter(lambda:f.read(1048576),b''): h.update(b)
 return h.hexdigest()

def alive(pid):
 kernel=ctypes.WinDLL('kernel32',use_last_error=True)
 kernel.OpenProcess.restype=ctypes.c_void_p
 handle=kernel.OpenProcess(0x1000,False,int(pid))
 if not handle:return False
 code=ctypes.c_ulong(); kernel.GetExitCodeProcess(ctypes.c_void_p(handle),ctypes.byref(code)); kernel.CloseHandle(ctypes.c_void_p(handle))
 return code.value==259

def wait(test,label,seconds=60):
 deadline=time.monotonic()+seconds
 while time.monotonic()<deadline:
  value=test()
  if value:return value
  time.sleep(.1)
 raise RuntimeError(label+' timed out')

def main():
 parser=argparse.ArgumentParser(); parser.add_argument('package',type=Path); parser.add_argument('--node',required=True); parser.add_argument('--fixture-python',required=True); parser.add_argument('--full',action='store_true'); a=parser.parse_args()
 repo=Path(__file__).resolve().parents[2]; app=repo/'desktop'
 fixture=Path(tempfile.mkdtemp(prefix='pc-local-'))
 package=a.package.resolve(); target=fixture/'中文 空格路径'/'程序 A'; shutil.copytree(package,target)
 second=fixture/'替换目录 B'; shutil.copytree(package,second)
 checks=[]; child=None; duplicate=None; moved=None; sid=None; readonly=False
 system=Path(os.environ['SystemRoot'])/'System32'
 powershell=system/'WindowsPowerShell/v1.0/powershell.exe'
 restricted=str(system)+os.pathsep+str(powershell.parent)
 original_env=dict(os.environ)
 marker='PC_SYNTHETIC_LEGACY_'+fixture.name
 sentinels=[fixture/'runtime/input/links.txt',fixture/'backend/runtime/state.json']
 for p in sentinels:p.parent.mkdir(parents=True,exist_ok=True); p.write_text(marker,encoding='utf-8')
 baseline={str(p):sha(p) for p in sentinels}
 try:
  manifest=json.loads((package/'FILES-SHA256.json').read_text(encoding='utf-8'))
  assert {p.relative_to(package).as_posix() for p in package.rglob('*') if p.is_file()}==set(manifest)|{'FILES-SHA256.json'}
  assert all((package/name).is_file() and sha(package/name)==entry['sha256'] for name,entry in manifest.items())
  forbidden={'state.json','instance.lock','node.exe','python.exe','.env'}
  assert not any(p.name.lower() in forbidden or p.suffix.lower() in {'.key','.pem','.secret'} for p in package.rglob('*') if p.is_file())
  checks.append({'id':'package-allowlist-and-hashes','status':'pass','detail':f'{len(manifest)} runtime files verified; no state/key/session/developer executable'})
  user=subprocess.check_output([str(system/'whoami.exe'),'/user','/fo','csv','/nh'],text=True)
  sid=next(csv.reader([user.strip()]))[1]
  assert target.is_relative_to(fixture)
  subprocess.run([str(system/'icacls.exe'),str(target),'/deny',f'*{sid}:(OI)(CI)(WD,AD)','/T','/C'],capture_output=True,check=True)
  readonly=True
  try:(target/'write-probe.tmp').write_text('must fail'); raise AssertionError('write unexpectedly allowed')
  except PermissionError:pass
  checks.append({'id':'program-directory-write-denied','status':'pass','detail':'Explicit OS deny ACL confirmed by a failed file creation, not a read-only attribute'})
  env={**original_env,'PATH':restricted,'LOCALAPPDATA':str(fixture/'normal-localappdata'),'PC_EXPERIMENT_DATA_DIR':str(fixture/'ignored-seam'),'PC_EXPERIMENT_PYTHON':'X:/missing-python.exe','PC_CONTRACT_PATH':'X:/missing-contract.yaml','PC_ALLOWED_ORIGIN':'https://ignored.example.invalid','PC_EXPERIMENT_HOLD_MS':'999999'}
  assert subprocess.run([str(system/'where.exe'),'node.exe'],env=env,capture_output=True).returncode!=0
  assert subprocess.run([str(system/'where.exe'),'python.exe'],env=env,capture_output=True).returncode!=0
  assert subprocess.run([str(system/'where.exe'),'uv.exe'],env=env,capture_output=True).returncode!=0
  product=Path(env['LOCALAPPDATA'])/'ProxyConverterStack'; logfile=product/'logs/main.log'
  def logs():
   if not logfile.exists():return []
   return [json.loads(line) for line in logfile.read_text(encoding='utf-8').splitlines() if line.strip()]
  child=subprocess.Popen([str(target/'ProxyConverter.exe')],cwd=fixture,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  ready=wait(lambda:next((x for x in logs() if x.get('event')=='backend-ready'),None),'normal packaged launch')
  backend=ready['servingPid']; assert alive(backend)
  actual=subprocess.check_output([str(powershell),'-NoProfile','-Command',f'[Console]::OutputEncoding=[System.Text.UTF8Encoding]::new(); (Get-CimInstance Win32_Process -Filter "ProcessId={int(backend)}").ExecutablePath'],text=True,encoding='utf-8').strip()
  assert Path(actual).resolve().is_relative_to(target)
  assert not (fixture/'ignored-seam').exists()
  assert (product/'data/state.json').exists()
  checks.append({'id':'normal-mode-frozen-backend-no-path-dev-tools','status':'pass','detail':'No Node/Python on PATH; bundled backend image verified; normal launch ignores experiment redirects and fake interpreter; product data external'})
  duplicate=subprocess.Popen([str(second/'ProxyConverter.exe')],cwd=fixture,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  assert duplicate.wait(timeout=15)==0
  wait(lambda:any(x.get('event')=='second-instance' for x in logs()),'second program directory focus')
  assert len([x for x in logs() if x.get('event')=='backend-spawn'])==1
  checks.append({'id':'two-program-directories-single-instance','status':'pass','detail':'Second executable directory exits after activating the first; only one backend spawned. This is not a cross-schema/real-version upgrade test.'})
  child.kill(); child.wait(timeout=10); wait(lambda:not alive(backend),'normal-mode owner reclamation',15)
  checks.append({'id':'normal-main-kill-owned-backend-gone','status':'pass'})
  if a.full:
   env={**original_env,'PATH':restricted,'PC_EXPERIMENT_PYTHON':a.fixture_python,'PC_SELFTEST_EXECUTABLE':str(target/'ProxyConverter.exe'),'PC_EXPERIMENT_DATA_DIR':str(fixture/'business'),'PC_EXPERIMENT_HOLD_MS':'12000','PC_SELFTEST_REPORT':str(app/'evidence/packaged-report.json')}
   subprocess.run([a.node,str(app/'scripts/selfcheck.mjs')],cwd=app,env=env,check=True)
   report=json.loads((app/'evidence/packaged-report.json').read_text(encoding='utf-8'))
   assert report['summary']['failed']==0
   checks.append({'id':'frozen-business-five-run-suite','status':'pass','detail':report['summary']})
   state_path=fixture/'business/data/state.json'
   old_state=json.loads(state_path.read_text(encoding='utf-8'))
   data_root=state_path.parent
   old_files={p.relative_to(data_root).as_posix():sha(p) for p in data_root.rglob('*') if p.is_file() and ('releases' in p.relative_to(data_root).parts or p.suffix=='.key')}
   moved_env={**env,'PC_EXPERIMENT_RUN_KIND':'owner-upgrade','PC_EXPERIMENT_HOLD_MS':'1500'}
   moved=subprocess.Popen([str(second/'ProxyConverter.exe'),'--pc-experiment=1'],cwd=fixture,env=moved_env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
   moved_log=fixture/'business/logs/main.log'
   def upgrade():
    for line in moved_log.read_text(encoding='utf-8').splitlines():
     message=json.loads(line).get('message','')
     if 'OWNER_UPGRADE_OK:' in message:return json.loads(message.split('OWNER_UPGRADE_OK:',1)[1])
    return None
   result=wait(upgrade,'program replacement data read',60)
   assert moved.wait(timeout=20)==0
   assert any(name.startswith('private/') and name.endswith('.key') for name in old_files)
   assert old_state['policy']['revision']==result['policyRevision']
   assert old_state['devices'][result['deviceId']]['revision']==result['deviceRevision']
   assert old_state['manifest']['devices'][result['deviceId']]['release_id']==result['previousRelease']
   assert all(sha(data_root/name)==h for name,h in old_files.items())
   checks.append({'id':'moved-program-preserves-state-key-artifacts','status':'pass','detail':'Different executable directory read and rendered saved device; old release and key hashes unchanged; explicit generation decrypted saved credentials and succeeded. Same-schema directory replacement, not a real release upgrade.'})
   env['PC_OWNER_REPORT']=str(app/'evidence/packaged-owner-report.json')
   subprocess.run([a.node,str(app/'scripts/selfcheck-owner.mjs')],cwd=app,env=env,check=True)
   report=json.loads((app/'evidence/packaged-owner-report.json').read_text(encoding='utf-8'))
   assert report['exit_code']==0
   checks.append({'id':'frozen-seven-stage-crash-suite','status':'pass','detail':f"{len(report['checks'])} fixed checks"})
  assert all(sha(Path(p))==h for p,h in baseline.items())
  checks.append({'id':'isolated-legacy-sentinels-unchanged','status':'pass','detail':'Both synthetic legacy runtime sentinels remain at the same paths with identical content'})
 except Exception as e:
  checks.append({'id':'portable-local-acceptance','status':'fail','detail':str(e).replace(str(fixture),'<fixture>').replace(str(repo),'<repo>')})
 finally:
  for owned in [child,duplicate,moved]:
   if owned is not None and owned.poll() is None:owned.kill(); owned.wait(timeout=10)
  if readonly:subprocess.run([str(system/'icacls.exe'),str(target),'/remove:d',f'*{sid}','/T','/C'],capture_output=True)
  expected=['package-allowlist-and-hashes','program-directory-write-denied','normal-mode-frozen-backend-no-path-dev-tools','two-program-directories-single-instance','normal-main-kill-owned-backend-gone','isolated-legacy-sentinels-unchanged']
  if a.full:expected+=['frozen-business-five-run-suite','frozen-seven-stage-crash-suite','moved-program-preserves-state-key-artifacts']
  complete=len(checks)==len(expected) and {x['id'] for x in checks}==set(expected)
  report={'package_files_manifest_sha256':sha(package/'FILES-SHA256.json'),'build_manifest_sha256':sha(package/'BUILD-MANIFEST.json'),'expected':expected,'manifest_complete':complete,'scope':'LOCAL Windows 11 verification, not a clean machine','checks':checks,'exit_code':int(not complete or any(x['status']!='pass' for x in checks)),'not_verified':['No separate machine or VM without development software was available.','Real save-dialog and tray clicks; actual release-to-release/schema migration; power-loss write windows.'],'fixture':'<isolated fixture>'}
  (app/'evidence/portable-local-report.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
  print(json.dumps(report,ensure_ascii=False))
 return report['exit_code']

if __name__=='__main__':raise SystemExit(main())
