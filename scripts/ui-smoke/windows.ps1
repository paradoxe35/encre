# Drives the frameless settings window on a Windows runner and records what Win32 reports.
# Usage: windows.ps1 <encre.exe> <output dir>
param([string]$App, [string]$Out)
$ErrorActionPreference = 'Continue'
New-Item -ItemType Directory -Force -Path $Out | Out-Null
$App = (Resolve-Path $App).Path
$Results = Join-Path $Out 'results.md'
$script:Failed = 0

Add-Type -AssemblyName System.Drawing
Add-Type @"
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class W {
  public delegate bool EnumProc(IntPtr h, IntPtr p);
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc f, IntPtr p);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] public static extern bool IsIconic(IntPtr h);
  [DllImport("user32.dll")] public static extern IntPtr GetWindow(IntPtr h, uint cmd);
  [DllImport("user32.dll", EntryPoint="GetWindowLongPtrW")] public static extern IntPtr GetWindowLongPtr(IntPtr h, int i);
  [StructLayout(LayoutKind.Sequential)] public struct RECT { public int L, T, R, B; }
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  [DllImport("user32.dll")] public static extern bool SetCursorPos(int x, int y);
  [DllImport("user32.dll")] public static extern void mouse_event(uint f, int x, int y, uint d, UIntPtr e);
  [DllImport("user32.dll")] public static extern void keybd_event(byte k, byte s, uint f, UIntPtr e);
  [DllImport("user32.dll")] public static extern bool SetProcessDPIAware();
  [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
  [DllImport("user32.dll")] public static extern bool ShowWindow(IntPtr h, int cmd);
  [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
  [DllImport("user32.dll")] public static extern bool AttachThreadInput(uint a, uint b, bool attach);
  [DllImport("kernel32.dll")] public static extern uint GetCurrentThreadId();
  public static void Type(string text) {
    foreach (char c in text.ToUpperInvariant()) { keybd_event((byte)c,0,0,UIntPtr.Zero); keybd_event((byte)c,0,2,UIntPtr.Zero); System.Threading.Thread.Sleep(40); }
  }
  // Windows lets only the foreground thread hand the foreground on; joining its input queue first does.
  public static bool Focus(IntPtr h) {
    uint pid;
    uint mine = GetCurrentThreadId(), fg = GetWindowThreadProcessId(GetForegroundWindow(), out pid);
    AttachThreadInput(mine, fg, true);
    bool ok = SetForegroundWindow(h);
    AttachThreadInput(mine, fg, false);
    return ok;
  }
  // The settings window: the widest top-level window titled Encre owned by the process.
  public static IntPtr Find(uint pid) {
    IntPtr best = IntPtr.Zero; int area = 0;
    EnumWindows((h, p) => {
      uint owner; GetWindowThreadProcessId(h, out owner);
      if (owner != pid) return true;
      var s = new StringBuilder(64); GetWindowText(h, s, 64);
      if (s.ToString() != "Encre") return true;
      RECT r; GetWindowRect(h, out r);
      int a = (r.R - r.L) * (r.B - r.T);
      if (a > area && r.R - r.L >= 300) { area = a; best = h; }
      return true;
    }, IntPtr.Zero);
    return best;
  }
  public static void Click(int x, int y) { SetCursorPos(x, y); System.Threading.Thread.Sleep(50); mouse_event(2,0,0,0,UIntPtr.Zero); mouse_event(4,0,0,0,UIntPtr.Zero); }
  public static void Drag(int x1, int y1, int x2, int y2) {
    SetCursorPos(x1, y1); System.Threading.Thread.Sleep(50); mouse_event(2,0,0,0,UIntPtr.Zero);
    for (int i = 1; i <= 10; i++) { SetCursorPos(x1 + (x2-x1)*i/10, y1 + (y2-y1)*i/10); System.Threading.Thread.Sleep(30); }
    mouse_event(4,0,0,0,UIntPtr.Zero);
  }
  public static void CtrlW() { keybd_event(0x11,0,0,UIntPtr.Zero); keybd_event(0x57,0,0,UIntPtr.Zero); keybd_event(0x57,0,2,UIntPtr.Zero); keybd_event(0x11,0,2,UIntPtr.Zero); }
}
"@
[W]::SetProcessDPIAware() | Out-Null

function Note($s) { $s | Tee-Object -FilePath $Results -Append }
function Pass($s) { Note "- PASS $s" }
function Fail($s) { Note "- FAIL $s"; $script:Failed = 1 }
function Info($s) { Note "- INFO $s" }
function Shot($name) {
  $b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
  $bmp = New-Object System.Drawing.Bitmap $b.Width, $b.Height
  $g = [System.Drawing.Graphics]::FromImage($bmp); $g.CopyFromScreen($b.Location, [System.Drawing.Point]::Empty, $b.Size)
  $bmp.Save((Join-Path $Out "$name.png")); $g.Dispose(); $bmp.Dispose()
}
Add-Type -AssemblyName System.Windows.Forms

# Found once while shown and kept: a minimized window sits at -32000 and is too small to find again.
$script:Hwnd = [IntPtr]::Zero
function Win {
  if ($script:Hwnd -eq [IntPtr]::Zero) { $script:Hwnd = [W]::Find([uint32]$script:Proc.Id) }
  $script:Hwnd
}
function Rect { $r = New-Object W+RECT; [W]::GetWindowRect((Win), [ref]$r) | Out-Null; $r }
function Shown { $h = Win; ($h -ne [IntPtr]::Zero) -and [W]::IsWindowVisible($h) -and -not [W]::IsIconic($h) }
function WaitShown { for ($i = 0; $i -lt 60; $i++) { if (Shown) { return $true }; Start-Sleep 1 }; $false }
function WaitGone { for ($i = 0; $i -lt 20; $i++) { if (-not (Shown)) { return $true }; Start-Sleep -Milliseconds 500 }; $false }
function Alive { -not $script:Proc.HasExited }
# A second launch hands over to the running copy, which shows its window.
function Relaunch { Start-Process -FilePath $App | Out-Null; Start-Sleep 3 }

$env:USERPROFILE = Join-Path $env:RUNNER_TEMP 'encre-home'
New-Item -ItemType Directory -Force -Path $env:USERPROFILE | Out-Null
Note "## Windows"
$script:Proc = Start-Process -FilePath $App -PassThru
if (WaitShown) { $r = Rect; Pass "settings window shows on first launch ($($r.R-$r.L) x $($r.B-$r.T))" } else {
  Fail "settings window never showed"; Shot 'no-window'
  Copy-Item -Path (Join-Path $env:USERPROFILE '.encre\logs\*') -Destination $Out -ErrorAction SilentlyContinue
  exit 1
}
Start-Sleep 2
Shot '01-open'

$h = Win
$style = [int64][W]::GetWindowLongPtr($h, -16); $ex = [int64][W]::GetWindowLongPtr($h, -20)
if (($style -band 0x00C00000) -eq 0) { Pass "no native title bar (WS_CAPTION absent)" } else { Fail "the window still has WS_CAPTION" }
if ((($ex -band 0x80) -eq 0) -and ([W]::GetWindow($h, 4) -eq [IntPtr]::Zero)) { Pass "shown in the taskbar and Alt-Tab (no WS_EX_TOOLWINDOW, no owner)" } else { Fail "hidden from the taskbar (WS_EX_TOOLWINDOW or an owner window)" }
Info ("window style 0x{0:X8}, extended 0x{1:X8} (WS_MINIMIZEBOX={2}, WS_EX_NOACTIVATE={3})" -f $style, $ex, (($style -band 0x00020000) -ne 0), (($ex -band 0x08000000) -ne 0))

# The bar's buttons sit 6 px from the right edge, each 40 px wide; the bar is 40 px tall.
# Minimize first with no drag before it, so a failure after the drag below is the drag's.
$r = Rect
[W]::Click($r.R - 66, $r.T + 20)
Start-Sleep 1
if ([W]::IsIconic((Win))) { Pass "the minimize button minimized the window" } else {
  Fail "the minimize button did not minimize the window"
  [W]::ShowWindow((Win), 6) | Out-Null
  Start-Sleep 1
  Info "ShowWindow(SW_MINIMIZE) called by the test minimized it: $([W]::IsIconic((Win)))"
}
Relaunch
if (-not (WaitShown)) { Fail "a relaunch did not restore the minimized window" }

$r = Rect
[W]::Drag($r.L + 150, $r.T + 20, $r.L + 270, $r.T + 100)
Start-Sleep 1
$r2 = Rect; $dx = $r2.L - $r.L; $dy = $r2.T - $r.T
if ([math]::Abs($dx - 120) -le 10 -and [math]::Abs($dy - 80) -le 10) { Pass "dragging the title bar moved the window by ($dx, $dy), asked (120, 80)" } else { Fail "dragging the title bar moved the window by ($dx, $dy), asked (120, 80)" }
Shot '02-dragged'

$r = Rect
[W]::Click($r.R - 66, $r.T + 20)
Start-Sleep 1
if ([W]::IsIconic((Win))) { Pass "the first click after a drag reached the minimize button" } else {
  [W]::Click($r.R - 66, $r.T + 20)
  Start-Sleep 1
  if ([W]::IsIconic((Win))) { Fail "the first click after a drag was lost; the second one minimized" } else { Fail "neither click after a drag minimized the window" }
}
Relaunch
if (WaitShown) { Pass "a relaunch restored the minimized window" } else { Fail "a relaunch did not restore the minimized window" }

$r = Rect
[W]::Click($r.R - 26, $r.T + 20)
if ((WaitGone) -and (Alive)) { Pass "the close button hid the window to the tray and Encre kept running" } else { Fail "the close button did not hide the window, or Encre quit" }
Relaunch
if (-not (WaitShown)) { Fail "relaunch after close did not show the window" }

# A real click into a field must take the keyboard, or nobody could type into the settings.
$r = Rect
[W]::Click($r.L + 300, $r.T + 240)
Start-Sleep -Milliseconds 500
$typedFocus = ([W]::GetForegroundWindow() -eq (Win))
if ($typedFocus) { Pass "a click into the API key field gave Encre's window the keyboard" } else { Fail "a click into the API key field did not give Encre's window the keyboard" }
[W]::Type('smoke')
Start-Sleep 1
Shot '03b-typed'
Info "typed 'smoke' into the API key field: see 03b-typed.png (the field should show five dots or 'smoke')"


# A focused field keeps Ctrl+W to itself, as listed in the PR; the AI tab, under the bar's left end,
# takes the focus from the field typed into above.
$r = Rect
[W]::Click($r.L + 40, $r.T + 65)
Start-Sleep -Milliseconds 500
$focused = ([W]::GetForegroundWindow() -eq (Win))
[W]::CtrlW()
if ((WaitGone) -and (Alive)) { Pass "Ctrl+W hid the window" } else {
  Fail "Ctrl+W did not hide the window (Encre's window had the keyboard focus after a click: $focused)"
  $forced = [W]::Focus((Win))
  Start-Sleep -Milliseconds 500
  Info "forced to the foreground: $forced, now focused: $([W]::GetForegroundWindow() -eq (Win))"
  [W]::CtrlW()
  Info "Ctrl+W once focused hid it: $(WaitGone)"
}
Relaunch
if (-not (WaitShown)) { Fail "relaunch after Ctrl+W did not show the window" }
Start-Sleep 1
Shot '03-shown-again'

# The backdrop is chosen when the window is built, so Encre is started again with Transparency effects off.
# New-Item -Force would recreate the key empty, which sends Fyne's theme watcher into a loop: it is only made when missing.
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize'
if (-not (Test-Path $key)) { New-Item -Path $key | Out-Null }
Stop-Process -Id $script:Proc.Id -Force -ErrorAction SilentlyContinue
$script:Proc.WaitForExit(10000) | Out-Null
Set-ItemProperty -Path $key -Name EnableTransparency -Value 0 -Type DWord
$script:Proc = Start-Process -FilePath $App -PassThru
$script:Hwnd = [IntPtr]::Zero
if (WaitShown) {
  Start-Sleep 2; Shot '04-transparency-off'
  Pass "a fresh launch with Transparency effects off shows the window: see 04-transparency-off.png (should be solid)"
} else {
  Shot '04-not-shown'
  Fail "a fresh launch with Transparency effects off did not show the window (alive: $(Alive))"
}
Set-ItemProperty -Path $key -Name EnableTransparency -Value 1 -Type DWord

Stop-Process -Id $script:Proc.Id -Force -ErrorAction SilentlyContinue
Copy-Item -Path (Join-Path $env:USERPROFILE '.encre\logs\*') -Destination $Out -ErrorAction SilentlyContinue
Note ""
Note "Screenshots to judge by eye: 01-open (no title bar, frost), 02-dragged (frost still lined up with the desktop), 03-shown-again, 04-transparency-off."
exit $script:Failed
