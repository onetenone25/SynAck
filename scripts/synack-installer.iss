; SynAck Windows Installer Script (Inno Setup 6)
; Satisfies Section 12 & Section 16 of 企划.md:
;   - GPL-3.0 license presentation
;   - NO startup entry, NO background Windows service (Section 14)
;   - Optional desktop shortcut & automatic Windows Firewall inbound allow rule (cleaned on uninstall)
;   - Uninstall prompts whether to delete %APPDATA%\SynAck user data (config, trusted list, logs)
;
; Build example:
;   iscc /DAppVersion=0.1.0 /DArch=amd64 /DBinaryPath=..\dist\synack-0.1.0-windows-amd64.exe scripts\synack-installer.iss

#ifndef AppVersion
  #define AppVersion "0.3.0"
#endif
#ifndef Arch
  #define Arch "amd64"
#endif
#ifndef BinaryPath
  #define BinaryPath "..\dist\synack-" + AppVersion + "-windows-" + Arch + ".exe"
#endif

[Setup]
AppId={{7B6F19D2-5C3A-4E8B-A1E9-5A8C92D14F20}
AppName=握手 SynAck
AppVersion={#AppVersion}
AppVerName=握手 SynAck {#AppVersion}
AppPublisher=SynAck Contributors
AppPublisherURL=https://github.com/onetenone25/SynAck
AppSupportURL=https://github.com/onetenone25/SynAck/issues
DefaultDirName={autopf}\SynAck
DefaultGroupName=握手 SynAck
LicenseFile=..\LICENSE
SetupIconFile=..\flutter_app\windows\runner\resources\app_icon.ico
OutputDir=..\dist
OutputBaseFilename=synack-{#AppVersion}-windows-{#Arch}-setup
Compression=lzma2/ultra64
SolidCompression=yes
WizardStyle=modern
PrivilegesRequired=admin
#if Arch == "amd64"
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
UninstallDisplayIcon={app}\synack.exe

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式 / Create a desktop shortcut"; GroupDescription: "附加选项 / Additional tasks:"
Name: "firewall"; Description: "添加 Windows 防火墙入站规则（允许局域网与 IPv6 直连）/ Add Windows Firewall inbound rule"; GroupDescription: "网络配置 / Network:"; Flags: checkedonce

[Files]
#ifdef AppDir
Source: "{#AppDir}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs
#else
Source: "{#BinaryPath}"; DestDir: "{app}"; DestName: "synack.exe"; Flags: ignoreversion
#endif
Source: "..\LICENSE"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\README.md"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\THIRD-PARTY-NOTICES.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\握手 SynAck"; Filename: "{app}\synack.exe"
Name: "{group}\卸载 握手 SynAck"; Filename: "{uninstallexe}"
Name: "{autodesktop}\握手 SynAck"; Filename: "{app}\synack.exe"; Tasks: desktopicon

[Run]
; Add inbound firewall rule only if user checked the task (removed cleanly on uninstall)
Filename: "netsh"; Parameters: "advfirewall firewall delete rule name=""SynAck"""; Flags: runhidden; Tasks: firewall
Filename: "netsh"; Parameters: "advfirewall firewall add rule name=""SynAck"" dir=in action=allow program=""{app}\synack.exe"" enable=yes profile=any"; Flags: runhidden; Tasks: firewall
Filename: "{app}\synack.exe"; Description: "启动 握手 SynAck / Launch SynAck"; Flags: nowait postinstall skipifsilent

[UninstallRun]
; Always remove firewall rule on uninstall so zero system residue remains (Section 14)
Filename: "netsh"; Parameters: "advfirewall firewall delete rule name=""SynAck"""; Flags: runhidden; RunOnceId: "RemoveSynAckFirewallRule"

[Code]
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
  FyneDir: String;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    DataDir := ExpandConstant('{userappdata}\SynAck');
    FyneDir := ExpandConstant('{userappdata}\fyne\org.synack.transfer');
    if DirExists(DataDir) or DirExists(FyneDir) then
    begin
      if MsgBox(
        '是否同时删除 握手 SynAck 的配置、已信任设备列表、界面偏好与日志？' + #13#10 +
        'Delete SynAck configuration, trusted devices, UI preferences, and logs?' + #13#10#13#10 +
        DataDir + #13#10 +
        '（注意：已接收保存的文件不会被删除 / Received files will NOT be deleted.）',
        mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
      begin
        if DirExists(DataDir) then DelTree(DataDir, True, True, True);
        if DirExists(FyneDir) then DelTree(FyneDir, True, True, True);
      end;
    end;
  end;
end;
