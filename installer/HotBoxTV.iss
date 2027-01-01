; Inno Setup script for HotBoxTV On Demand.
;   build_electron.bat  -> the Electron app (dist\electron\HotBoxTV, compiled with /DElectron)
;   build_installer.bat -> the single-exe WebView2 app (dist\HotBoxTV.exe)
; Both use the same AppId, so either one upgrades the other in place and keeps {app}\data.
#define AppName "HotBoxTV On Demand"
#define AppVersion "1.0.0"
#define AppExe "HotBoxTV.exe"

[Setup]
AppId={{7D3C5E1A-4B2F-4C8D-9A6E-2F1B8C0D5E77}
AppName={#AppName}
AppVersion={#AppVersion}
AppPublisher=HotBoxTV
DefaultDirName={autopf}\{#AppName}
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
OutputDir=..\dist
OutputBaseFilename=HotBoxTV-OnDemand-Setup
SetupIconFile=..\public\favicon.ico
UninstallDisplayIcon={app}\{#AppExe}
WizardImageFile=wizard.bmp
WizardSmallImageFile=wizard_small.bmp
WizardStyle=modern
Compression=lzma2
SolidCompression=yes
CloseApplications=yes
CloseApplicationsFilter=*.exe

[Tasks]
Name: "desktopicon"; Description: "Create a &desktop shortcut"; GroupDescription: "Shortcuts:"

[InstallDelete]
; remove files of the other kind of build / an older Electron version (accounts in {app}\data are untouched)
Type: filesandordirs; Name: "{app}\resources"
Type: filesandordirs; Name: "{app}\locales"
Type: files; Name: "{app}\*.pak"
Type: files; Name: "{app}\*.dll"
Type: files; Name: "{app}\*.bin"
Type: files; Name: "{app}\*.dat"
Type: filesandordirs; Name: "{app}\mpv"

[Files]
#ifdef Electron
Source: "..\dist\electron\HotBoxTV\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs
#else
Source: "..\dist\{#AppExe}"; DestDir: "{app}"; Flags: ignoreversion
; the HotBoxTV player (mpv), bundled by build-installer.ps1 / get-mpv.ps1
Source: "..\dist\mpv\*"; DestDir: "{app}\mpv"; Flags: ignoreversion recursesubdirs createallsubdirs skipifsourcedoesntexist
#endif
Source: "..\README.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppName}"; Filename: "{app}\{#AppExe}"; WorkingDir: "{app}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; WorkingDir: "{app}"; Tasks: desktopicon

[Run]
Filename: "{app}\{#AppExe}"; Description: "Launch {#AppName}"; WorkingDir: "{app}"; Flags: nowait postinstall skipifsilent

[Code]
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
  begin
    if MsgBox('Also delete your HotBoxTV accounts, settings and cache?' + #13#10 + '(Choose No to keep them for a future install.)', mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
    begin
      DelTree(ExpandConstant('{app}\data'), True, True, True);
      DelTree(ExpandConstant('{localappdata}\HotBoxTV On Demand'), True, True, True);
    end;
  end;
end;
