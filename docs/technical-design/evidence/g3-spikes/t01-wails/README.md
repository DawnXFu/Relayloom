# T01 · Wails v3 Windows 独立实验

将本目录文件复制到新的临时目录，在副本中执行。WebView2 使用独立 profile。样例只有三项绑定，事件传递字符串 revision，文件选择器只返回是否选择，使用约定目录的合成文件。

```powershell
$env:GOTOOLCHAIN = 'go1.27.4'
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0
npm ci
New-Item -ItemType Directory -Force dist | Out-Null
Set-Content dist/placeholder.txt 'binding generation placeholder'
wails3 generate bindings -ts -i -d bindings .
node_modules/.bin/tsc.cmd --noEmit --jsx react-jsx --target ES2022 --module ESNext --moduleResolution bundler --strict main.tsx
node_modules/.bin/vite.cmd build
go build -o relayloom-g3-spike.exe .
./smoke.ps1 -Exe ./relayloom-g3-spike.exe
```

桌面验证时打开样例窗口，点击 **Open file dialog**，选取样例自己的 `index.html`，核对界面显示 `Selected`。脚本记录启动时间与宿主进程工作集，不含完整 WebView2 进程树。

解压官方 NuGet `Microsoft.Windows.SDK.BuildTools` 10.0.26100.9457 至临时目录，验证 `makeappx.exe` Authenticode 签名并将其所在 x64 目录加入当前进程 PATH，然后在样例副本运行下列命令。安装注册、干净系统及实际操作托盘菜单仍待验。[打包日志](package-result.txt)

```powershell
wails3 generate build-assets -dir ./installer-assets -name relayloom-g3-spike -binaryname relayloom-g3-spike -productname 'Relayloom G3 Spike' -productidentifier dev.relayloom.g3.spike
wails3 tool msix -arch x64 -config ./installer-assets/config.yml -executable ./relayloom-g3-spike.exe -name relayloom-g3-spike.exe -publisher 'CN=Relayloom G3 Spike' -out ./relayloom-g3-spike.msix
makeappx unpack /p ./relayloom-g3-spike.msix /d ./unpacked
Get-FileHash ./relayloom-g3-spike.exe,./unpacked/relayloom-g3-spike.exe
./smoke.ps1 -Exe ./unpacked/relayloom-g3-spike.exe
```
