Unicode true

####
## modelmux — the Windows installer of the hub and its command line.
##
## Per-user, no elevation: %LOCALAPPDATA%\Programs\modelmux, its own entry in
## Settings → Apps (HKCU\...\Uninstall\modelmux). What it puts on disk is one
## file, modelmux.exe, plus uninstall.exe.
##
## PATH is edited by the installed modelmux.exe itself (`modelmux path
## add|remove`, internal/cli/path_windows.go), not from here: NSIS's registry
## strings stop at 1024 characters and PowerShell's SetEnvironmentVariable
## expands %VARS% — each corrupts a PATH. An installer that shells out to
## PowerShell is also the shape Defender's cloud model flags.
##
## Built by installer/windows/build.ps1 and .github/workflows/build.yml:
##   makensis /INPUTCHARSET UTF8 -DVERSION=<x.y.z> -DEXE=<modelmux.exe> -DOUTFILE=<path>\modelmux-setup.exe
##            installer\windows\modelmux.nsi
##
## `/S /D=<folder>` (NSIS's own silent switches, /D= last and unquoted) is how
## the future auto-updater will hand a new release to this installer: it
## replaces the copy in the running folder and the updater restarts the hub.
####

!ifndef VERSION
  !define VERSION "0.0.0"
!endif
!ifndef EXE
  !define EXE "..\..\modelmux.exe"
!endif
!ifndef OUTFILE
  !define OUTFILE "modelmux-setup.exe"
!endif

!define PRODUCT     "modelmux"
!define UNINST_KEY  "Software\Microsoft\Windows\CurrentVersion\Uninstall\modelmux"

VIProductVersion "${VERSION}.0"
VIFileVersion    "${VERSION}.0"
VIAddVersionKey "CompanyName"     "modelmux contributors"
VIAddVersionKey "FileDescription" "modelmux Installer"
VIAddVersionKey "ProductVersion"  "${VERSION}"
VIAddVersionKey "FileVersion"     "${VERSION}"
VIAddVersionKey "ProductName"     "${PRODUCT}"
VIAddVersionKey "LegalCopyright"  "MIT License"

ManifestDPIAware true
RequestExecutionLevel user
Name "${PRODUCT}"
OutFile "${OUTFILE}"
InstallDir "$LOCALAPPDATA\Programs\${PRODUCT}"
ShowInstDetails show
ShowUninstDetails show
SetCompressor /SOLID lzma

!include "MUI2.nsh"
!include "FileFunc.nsh"

!define MUI_ICON   "..\..\docs\assets\modelmux.ico"
!define MUI_UNICON "..\..\docs\assets\modelmux.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_WELCOMEPAGE_TEXT "$(welcomeText)"
!define MUI_FINISHPAGE_TEXT  "$(finishText)"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_INSTFILES

# English first: a machine whose language matches no table falls back to it.
!insertmacro MUI_LANGUAGE "English"
LangString welcomeText ${LANG_ENGLISH} "Installs modelmux — one OpenAI-shaped endpoint in front of every model server on this machine — with the hub and its command line in one file.$\r$\n$\r$\nIt goes into your own user folder and onto your user PATH; no administrator rights are needed.$\r$\n$\r$\nClose a hub running from this folder before you continue."
LangString finishText  ${LANG_ENGLISH} "Done. Open a NEW terminal (Windows Terminal, PowerShell or Command Prompt) and run:$\r$\n$\r$\n    modelmux init$\r$\n    modelmux -config hub.json$\r$\n$\r$\nThen open http://127.0.0.1:11435/ in a browser. To remove: Settings → Apps → modelmux."
LangString inUse       ${LANG_ENGLISH} "modelmux is still running from this folder. Stop it (Ctrl+C in its terminal), then press Retry."
LangString pathFailed  ${LANG_ENGLISH} "The files are installed, but the folder could not be added to PATH. Run this in a terminal:$\r$\n$\r$\n    $\"$INSTDIR\modelmux.exe$\" path add"

# Thai, guarded on the language file being in the runner's NSIS — an
# English-only installer is a small loss, one that does not build is the
# whole release.
!if /FileExists "${NSISDIR}\Contrib\Language files\Thai.nlf"
  !insertmacro MUI_LANGUAGE "Thai"
  LangString welcomeText ${LANG_THAI} "ติดตั้ง modelmux — ปลายทางรูปทรง OpenAI หนึ่งเดียวที่อยู่หน้าเซิร์ฟเวอร์โมเดลทุกตัวบนเครื่องนี้ — พร้อม hub และบรรทัดคำสั่งในไฟล์เดียว$\r$\n$\r$\nลงในโฟลเดอร์ของผู้ใช้และเพิ่มลง PATH ของผู้ใช้ ไม่ต้องใช้สิทธิ์ผู้ดูแลระบบ$\r$\n$\r$\nปิด hub ที่รันจากโฟลเดอร์นี้อยู่ก่อนกดถัดไป"
  LangString finishText  ${LANG_THAI} "เสร็จแล้ว เปิดเทอร์มินัลใหม่ (Windows Terminal, PowerShell หรือ Command Prompt) แล้วรัน$\r$\n$\r$\n    modelmux init$\r$\n    modelmux -config hub.json$\r$\n$\r$\nแล้วเปิด http://127.0.0.1:11435/ ในเบราว์เซอร์ ถ้าจะถอน: ตั้งค่า → แอป → modelmux"
  LangString inUse       ${LANG_THAI} "modelmux ยังรันอยู่จากโฟลเดอร์นี้ หยุดก่อน (Ctrl+C ในเทอร์มินัลของมัน) แล้วกดลองใหม่"
  LangString pathFailed  ${LANG_THAI} "ติดตั้งไฟล์แล้ว แต่เพิ่มโฟลเดอร์ลง PATH ไม่สำเร็จ ให้รันคำสั่งนี้ในเทอร์มินัล:$\r$\n$\r$\n    $\"$INSTDIR\modelmux.exe$\" path add"
!else
  !warning "Thai.nlf not found in this NSIS install — building an English-only installer."
!endif

# A running exe cannot be overwritten. Opening it for append fails the same
# way, so ask before copying rather than let File fail half way.
!macro modelmux.waitFree FILE ID
  !define _WF_ID ${ID}
  wait_${_WF_ID}:
    IfFileExists "${FILE}" 0 free_${_WF_ID}
    ClearErrors
    FileOpen $0 "${FILE}" a
    IfErrors 0 close_${_WF_ID}
    MessageBox MB_RETRYCANCEL|MB_ICONEXCLAMATION "$(inUse)" /SD IDCANCEL IDRETRY wait_${_WF_ID}
    Abort
  close_${_WF_ID}:
    FileClose $0
  free_${_WF_ID}:
  !undef _WF_ID
!macroend

Section
  SetShellVarContext current
  SetOutPath $INSTDIR
  !insertmacro modelmux.waitFree "$INSTDIR\modelmux.exe" i1

  File /oname=modelmux.exe "${EXE}"
  WriteUninstaller "$INSTDIR\uninstall.exe"

  DetailPrint "PATH: $INSTDIR"
  nsExec::ExecToLog '"$INSTDIR\modelmux.exe" path add "$INSTDIR"'
  Pop $0
  StrCmp $0 "0" +2
    MessageBox MB_OK|MB_ICONEXCLAMATION "$(pathFailed)" /SD IDOK

  ${GetSize} "$INSTDIR" "/S=0K" $1 $2 $3
  WriteRegStr   HKCU "${UNINST_KEY}" "DisplayName"          "${PRODUCT}"
  WriteRegStr   HKCU "${UNINST_KEY}" "DisplayVersion"       "${VERSION}"
  WriteRegStr   HKCU "${UNINST_KEY}" "Publisher"            "modelmux contributors"
  WriteRegStr   HKCU "${UNINST_KEY}" "DisplayIcon"          "$INSTDIR\modelmux.exe"
  WriteRegStr   HKCU "${UNINST_KEY}" "InstallLocation"      "$INSTDIR"
  WriteRegStr   HKCU "${UNINST_KEY}" "URLInfoAbout"         "https://github.com/Mikedev115/modelmux"
  WriteRegStr   HKCU "${UNINST_KEY}" "UninstallString"      '"$INSTDIR\uninstall.exe"'
  WriteRegStr   HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize"        $1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify"             1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair"             1
SectionEnd

Section "uninstall"
  SetShellVarContext current
  !insertmacro modelmux.waitFree "$INSTDIR\modelmux.exe" u1
  # PATH first, while modelmux.exe is still there to do it.
  nsExec::ExecToLog '"$INSTDIR\modelmux.exe" path remove "$INSTDIR"'
  Pop $0

  Delete "$INSTDIR\modelmux.exe"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINST_KEY}"
  # hub.json, keys and logs live wherever the user keeps them — never removed here.
SectionEnd
