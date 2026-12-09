; Relayloom Windows x64 installer definition (Inno Setup 6).
; All version numbers and staging paths are injected by scripts/package-windows.ps1
; from the single source of truth (VERSION) — never hardcode a release version here.

#ifndef MyAppVersion
  #error "MyAppVersion must be passed via /DMyAppVersion=..."
#endif
#ifndef MyWinVersion
  #error "MyWinVersion must be passed via /DMyWinVersion=..."
#endif
#ifndef MySourceDir
  #error "MySourceDir must be passed via /DMySourceDir=..."
#endif
#ifndef MyOutputDir
  #error "MyOutputDir must be passed via /DMyOutputDir=..."
#endif
#ifndef MyOutputBaseFilename
  #error "MyOutputBaseFilename must be passed via /DMyOutputBaseFilename=..."
#endif
#ifndef MyAssetsDir
  #define MyAssetsDir "assets"
#endif

[Setup]
AppId={{9F2D4E1B-8C3A-4F7D-A219-6E5B8C4F1A20}
AppName=Relayloom
AppVersion={#MyAppVersion}
AppVerName=Relayloom {#MyAppVersion}
AppPublisher=Relayloom Contributors
VersionInfoVersion={#MyWinVersion}
VersionInfoProductName=Relayloom
VersionInfoDescription=Relayloom Windows Setup
DefaultDirName={localappdata}\Programs\Relayloom
PrivilegesRequired=lowest
DisableWelcomePage=no
DisableProgramGroupPage=yes
DisableReadyPage=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
SetupIconFile={#MyAssetsDir}\relayloom.ico
UninstallDisplayIcon={app}\relayloom.exe
UninstallDisplayName=Relayloom
WizardStyle=modern dynamic
WizardImageFile={#MyAssetsDir}\wizard-banner.bmp
WizardImageFileDynamicDark={#MyAssetsDir}\wizard-banner-dark.bmp
WizardSmallImageFile={#MyAssetsDir}\wizard-small.bmp
WizardSmallImageFileDynamicDark={#MyAssetsDir}\wizard-small.bmp
WizardImageAlphaFormat=premultiplied
OutputDir={#MyOutputDir}
OutputBaseFilename={#MyOutputBaseFilename}
Compression=lzma2/ultra64
SolidCompression=yes
CloseApplications=yes
CloseApplicationsFilter=relayloom.exe
ShowLanguageDialog=auto

[Languages]
Name: "chinesesimplified"; MessagesFile: "ChineseSimplified.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[CustomMessages]
chinesesimplified.LaunchAtStartup=开机自动启动（静默缩入系统托盘）
english.LaunchAtStartup=Launch automatically at sign-in (start minimized to tray)
chinesesimplified.RunAfterInstall=立即运行 Relayloom
english.RunAfterInstall=Launch Relayloom now
chinesesimplified.UninstallDeleteDataPrompt=是否同时删除 Relayloom 的本地数据（配置、订阅数据库和已下载内核）？%n%n位置：%LOCALAPPDATA%\Relayloom-v2%n%n选择“否”将保留配置，便于以后重装恢复。
english.UninstallDeleteDataPrompt=Do you also want to remove Relayloom's local workspace data (configurations, SQLite database, and downloaded kernels)?%n%nLocation: %LOCALAPPDATA%\Relayloom-v2%n%nChoose No to keep your data for a future reinstall.

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"
Name: "autostart"; Description: "{cm:LaunchAtStartup}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#MySourceDir}\relayloom.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MySourceDir}\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MySourceDir}\README.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#MySourceDir}\THIRD_PARTY_LICENSES.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Relayloom"; Filename: "{app}\relayloom.exe"
Name: "{autodesktop}\Relayloom"; Filename: "{app}\relayloom.exe"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Software\Microsoft\CurrentVersion\Run"; ValueType: string; ValueName: "Relayloom"; ValueData: """{app}\relayloom.exe"" --tray"; Flags: uninsdeletevalue; Tasks: autostart

[Run]
Filename: "{app}\relayloom.exe"; Description: "{cm:RunAfterInstall}"; Flags: nowait postinstall skipifsilent

[Code]
procedure StopRunningRelayloom;
var
  ResultCode: Integer;
begin
  { Try a graceful window close first, then force-close any tray-resident process
    holding relayloom.exe so upgrades and uninstalls never fail on file locks. }
  Exec('taskkill.exe', '/IM relayloom.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Sleep(400);
  Exec('taskkill.exe', '/F /IM relayloom.exe', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Sleep(200);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  StopRunningRelayloom;
  Result := '';
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then
  begin
    StopRunningRelayloom;
  end
  else if (CurUninstallStep = usPostUninstall) and (not UninstallSilent) then
  begin
    if MsgBox(ExpandConstant('{cm:UninstallDeleteDataPrompt}'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
    begin
      DelTree(ExpandConstant('{localappdata}\Relayloom-v2'), True, True, True);
    end;
  end;
end;
