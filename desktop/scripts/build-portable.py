from pathlib import Path
import argparse, hashlib, importlib.metadata as meta, json, os, shutil, subprocess, sys, tempfile, zipfile, tomllib, uuid
from packaging.requirements import Requirement

def digest(p):
 h=hashlib.sha256()
 with p.open('rb') as f:
  for block in iter(lambda:f.read(1024*1024), b''): h.update(block)
 return h.hexdigest()

def run(cmd,cwd):
 subprocess.run([str(x) for x in cmd],cwd=cwd,check=True)

def build():
 parser=argparse.ArgumentParser()
 parser.add_argument('--development',action='store_true')
 parser.add_argument('--output',type=Path)
 args=parser.parse_args()
 repo=Path(__file__).resolve().parents[2]
 app=repo/'desktop'
 commit=subprocess.check_output(['git','rev-parse','HEAD'],cwd=repo,text=True).strip()
 dirty=bool(subprocess.check_output(['git','status','--porcelain'],cwd=repo,text=True).strip())
 if not args.development:
  tag=subprocess.run(['git','describe','--exact-match','--tags','HEAD'],cwd=repo,capture_output=True,text=True)
  if dirty or tag.returncode: raise SystemExit('Formal assets require a clean committed tag; use --development for local experiments.')
 parent=(args.output or repo/'tmp'/'portable').resolve(); parent.mkdir(parents=True,exist_ok=True)
 staging=Path(tempfile.mkdtemp(prefix='pc-portable-'))
 version=json.loads((app/'package.json').read_text(encoding='utf-8'))['version']
 assert tomllib.loads((repo/'backend/pyproject.toml').read_text(encoding='utf-8'))['project']['version']==version, 'Product/backend versions differ'
 label=f'Relayloom-{version}'+(f'-dev-{commit[:7]}' if args.development else '')+'-win-x64'
 package=staging/label; package.mkdir()
 # A synthetic old-runtime fixture lives inside this build's own staging.
 # Recursive repository packaging would leak it; allowlist assembly must not.
 sentinel=('RL_PACKAGE_GUARD_'+uuid.uuid4().hex).encode()
 guards=[staging/'legacy-fixture/runtime/private.key',staging/'legacy-fixture/backend/runtime/state.json']
 for p in guards:p.parent.mkdir(parents=True,exist_ok=True); p.write_bytes(sentinel)
 guard_hashes={str(p):digest(p) for p in guards}
 node=shutil.which('node')
 if not node: raise SystemExit('Node.js is required on the build machine only')
 run([node,app/'node_modules/typescript/bin/tsc','--noEmit'],app)
 run([node,app/'node_modules/vite/bin/vite.js','build'],app)
 frozen=staging/'frozen'
 run([sys.executable,'-m','PyInstaller','--noconfirm','--onedir','--console','--noupx','--name','relayloom-backend','--paths',repo/'backend/src','--distpath',frozen,'--workpath',staging/'pyinstaller-work','--specpath',staging,app/'backend/launch.py'],repo)
 # Copy only dependency-produced runtime and explicit application resources.
 electron=app/'node_modules/electron/dist'
 if not (electron/'electron.exe').is_file(): raise SystemExit('Install the locked Electron binary first')
 for item in electron.iterdir():
  if item.name in {'resources','version'}: continue
  destination=package/('Relayloom.exe' if item.name=='electron.exe' else item.name)
  if item.is_dir(): shutil.copytree(item,destination)
  else: shutil.copy2(item,destination)
 # electron.exe keeps Electron's own version resource (ProductName=Electron,
 # FileVersion=44.10.0, OriginalFilename=electron.exe), so a renamed copy reads as
 # the old framework build in Windows Properties. Stamp the product identity in
 # before any manifest digest is taken.
 run([node,app/'scripts/stamp-exe-version.mjs','--exe',package/'Relayloom.exe','--product','Relayloom','--description','Relayloom desktop workbench','--version',version,'--build-id',commit[:7]]+(['--development'] if args.development else []),repo)

 target=package/'resources/app'; target.mkdir(parents=True)
 for name in ['electron','dist']:
  shutil.copytree(app/name,target/name)
 (target/'assets').mkdir()
 shutil.copy2(app/'assets/tray-32.png',target/'assets/tray-32.png')
 # Test-only manifests are inert resources: normal launch exposes no probes.
 for name in ['checks.manifest.json','checks.restart.manifest.json','checks.startup.manifest.json']:
  shutil.copy2(app/name,target/name)
 (target/'package.json').write_text(json.dumps({'name':'relayloom-desktop','version':version,'main':'electron/main.cjs'},indent=2),encoding='utf-8')
 shutil.copytree(frozen/'relayloom-backend',target/'backend')
 (target/'contracts').mkdir(); shutil.copy2(repo/'contracts/openapi.yaml',target/'contracts/openapi.yaml')
 licenses=package/'licenses'; licenses.mkdir()
 dependencies=[]
 runtime_names=set()
 queue=list(tomllib.loads((repo/'backend/pyproject.toml').read_text(encoding='utf-8'))['project']['dependencies'])
 while queue:
  req=Requirement(queue.pop())
  if req.marker and not req.marker.evaluate({'extra':''}): continue
  normalized=req.name.lower().replace('_','-')
  if normalized in runtime_names: continue
  runtime_names.add(normalized)
  queue.extend(meta.requires(req.name) or [])
 for dist in meta.distributions():
  name=dist.metadata['Name']; normalized=name.lower().replace('_','-')
  # The editable first-party project is not a third-party dependency notice.
  if normalized=='relayloom-backend': continue
  # Freezer hooks can embed build helpers (for example setuptools).
  # Include the entire installed build environment's notices conservatively,
  # including vendored notices, rather than omit their runtime imports.
  dest=licenses/('python-'+normalized); copied=[]
  for entry in dist.files or []:
   if any(token in Path(str(entry)).name.lower() for token in ['license','copying','notice']):
    src=Path(dist.locate_file(entry))
    if src.is_file():
     dest.mkdir(exist_ok=True); out=dest/Path(str(entry)); out.parent.mkdir(parents=True,exist_ok=True)
     shutil.copy2(src,out); copied.append(out.relative_to(package).as_posix())
  if not copied: raise SystemExit(f'Missing license text for {name}; do not silently distribute without it')
  dependencies.append({'ecosystem':('python-runtime' if normalized in runtime_names else 'python-freezer-environment-notice'),'name':name,'version':dist.version,'licenses':copied})
 python_license=Path(sys.base_prefix)/'LICENSE.txt'
 if not python_license.exists(): raise SystemExit('Python license is missing')
 shutil.copy2(python_license,licenses/'Python-LICENSE.txt')
 # Conservative production npm closure. Build-only dependencies are omitted;
 # Electron/Chromium full third-party notices are included by its runtime tree.
 lock=json.loads((app/'package-lock.json').read_text(encoding='utf-8'))
 for key,entry in lock['packages'].items():
  if not key or (entry.get('dev') and key!='node_modules/vite'): continue
  folder=app/key
  if not folder.exists(): continue
  metadata=json.loads((folder/'package.json').read_text(encoding='utf-8'))
  name=metadata['name']; dest=licenses/('npm-'+name.replace('/','-').replace('@','')+'-'+metadata['version'])
  copied=[]
  for src in folder.iterdir():
   if src.is_file() and src.name.lower().startswith(('license','copying','notice')):
    dest.mkdir(exist_ok=True); out=dest/src.name; shutil.copy2(src,out); copied.append(out.relative_to(package).as_posix())
  if not copied and name=='@ant-design/icons-svg':
   # Both installed packages point to ant-design/ant-design-icons; its root
   # MIT license was checked against the official repository LICENSE.
   src=app/'node_modules/@ant-design/icons/LICENSE'
   dest.mkdir(exist_ok=True); out=dest/'LICENSE'; shutil.copy2(src,out)
   copied.append(out.relative_to(package).as_posix())
  if not copied:
   readme=folder/'README.md'
   if readme.exists():
    text=readme.read_text(encoding='utf-8')
    if '## License' in text and 'Permission is hereby granted' in text:
     dest.mkdir(exist_ok=True); out=dest/'LICENSE-from-README.md'
     out.write_text(text[text.index('## License'):],encoding='utf-8'); copied.append(out.relative_to(package).as_posix())
  if not copied: raise SystemExit(f'Missing npm license text: {name}')
  dependencies.append({'ecosystem':('npm-build-helper-notice' if entry.get('dev') else 'npm-production-closure'),'name':name,'version':metadata['version'],'licenses':copied})
 source_files={p.relative_to(repo).as_posix():digest(p) for base in [repo/'backend/src',app/'src',app/'electron',app/'backend',repo/'contracts'] for p in base.rglob('*') if p.is_file() and p.suffix in {'.py','.cjs','.yaml','.ts','.tsx','.css','.json','.html'}}
 source_files['desktop/assets/tray-32.png']=digest(app/'assets/tray-32.png')
 source_files.update({p.relative_to(repo).as_posix():digest(p) for p in [app/'package-lock.json',repo/'backend/uv.lock',app/'package.json',app/'vite.config.mts',app/'index.html',app/'tsconfig.json',app/'scripts/build-portable.py',app/'scripts/stamp-exe-version.mjs',repo/'backend/pyproject.toml']})
 manifest={'build_node':subprocess.check_output([node,'--version'],text=True).strip(),'vite':json.loads((app/'node_modules/vite/package.json').read_text(encoding='utf-8'))['version'],'source_files_sha256':source_files,'product':'Relayloom','version':version,'development':args.development,'source_commit':commit,'source_dirty':dirty,'python':sys.version.split()[0],'pyinstaller':meta.version('pyinstaller'),'electron':json.loads((app/'node_modules/electron/package.json').read_text())['version'],'dependencies':dependencies,'acceptance':'Local development artifact only; no clean-machine acceptance or formal release inferred.'}
 (package/'BUILD-MANIFEST.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')
 (package/'README.txt').write_text('Relayloom - local development verification build\n\nRun Relayloom.exe on Windows 11 x64.\nClose hides to the tray; choose Exit to stop the app. Active generation blocks normal exit.\nData stays under %LOCALAPPDATA%/Relayloom/ and is not imported from old web/CLI data.\nKeep state, private key and releases together when backing up.\nThird-party notices are in licenses/ and LICENSES.chromium.html.\nThis is not a formal release or a clean-machine acceptance result.\n',encoding='utf-8')
 files={p.relative_to(package).as_posix():{'bytes':p.stat().st_size,'sha256':digest(p)} for p in package.rglob('*') if p.is_file()}
 (package/'FILES-SHA256.json').write_text(json.dumps(files,indent=2)+'\n',encoding='utf-8')
 archive=staging/(label+'.zip')
 # Electron's npm payload carries 1980-01-01 file times; copying them into the ZIP made
 # every extracted file look older than the build (Explorer showed 1980), so a fresh
 # package was mistaken for an old one. Pin all entries to the source commit's timestamp:
 # reproducible archives, and no entry can predate the code it was built from.
 commit_time=subprocess.check_output(['git','show','-s','--format=%cd','--date=format:%Y%m%d%H%M%S',commit],cwd=repo,text=True).strip()
 zip_time=(int(commit_time[0:4]),int(commit_time[4:6]),int(commit_time[6:8]),int(commit_time[8:10]),int(commit_time[10:12]),int(commit_time[12:14]))
 with zipfile.ZipFile(archive,'w',zipfile.ZIP_DEFLATED,compresslevel=6) as z:
  for p in sorted(package.rglob('*')):
   if not p.is_file():continue
   info=zipfile.ZipInfo(str(Path(label)/p.relative_to(package)),date_time=zip_time)
   info.compress_type=zipfile.ZIP_DEFLATED; info.external_attr=0o644<<16
   with p.open('rb') as source,z.open(info,'w') as sink: shutil.copyfileobj(source,sink)
 assert all(digest(Path(p))==h for p,h in guard_hashes.items()), 'Legacy fixture modified'
 for p in package.rglob('*'):
  if not p.is_file():continue
  with p.open('rb') as stream:
   tail=b''
   for part in iter(lambda:stream.read(1048576),b''):
    assert sentinel not in tail+part, 'Synthetic private sentinel leaked into package'
    tail=part[-len(sentinel):]
 checksum=digest(archive)
 destination=parent/staging.name; destination.mkdir()
 persistent_archive=destination/archive.name
 shutil.copy2(archive,persistent_archive)
 (destination/(archive.name+'.sha256')).write_text(f'{checksum}  {archive.name}\n',encoding='ascii')
 result={'archive':str(persistent_archive),'package':str(package),'sha256':checksum,'file_count':len(files),'legacy_sentinels_unchanged':True,'sentinels_absent_from_package':True,'development':args.development,'source_commit':commit}
 (parent/'latest.json').write_text(json.dumps(result,indent=2)+'\n',encoding='utf-8')
 print(json.dumps(result))

if __name__=='__main__': build()
