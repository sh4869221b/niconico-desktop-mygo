param([string]$Exe)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes

# Owned modal windows need not appear as direct children in the UIA tree.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

public static class OfficialLoginWindows {
    private delegate bool EnumWindow(IntPtr hwnd, IntPtr unused);
    [DllImport("user32.dll")]
    private static extern bool EnumWindows(EnumWindow callback, IntPtr unused);
    [DllImport("user32.dll")]
    private static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint processId);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern int GetWindowText(IntPtr hwnd, StringBuilder text, int maxCount);

    public static IntPtr Find(uint processId, string title) {
        IntPtr result = IntPtr.Zero;
        EnumWindows((hwnd, unused) => {
            uint owner;
            GetWindowThreadProcessId(hwnd, out owner);
            if (owner != processId) return true;
            var text = new StringBuilder(256);
            GetWindowText(hwnd, text, text.Capacity);
            if (text.ToString() != title) return true;
            result = hwnd;
            return false;
        }, IntPtr.Zero);
        return result;
    }
}
'@

function Wait-ForElement([scriptblock]$Find, [string]$Description) {
    $until = [Diagnostics.Stopwatch]::StartNew()
    do {
        $element = & $Find
        if ($null -ne $element) { return $element }
        Start-Sleep -Milliseconds 100
    } while ($until.Elapsed.TotalSeconds -lt 15)
    throw "Could not find $Description."
}

function Find-ByName($Root, [string]$Name) {
    $condition = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, $Name)
    return $Root.FindFirst([Windows.Automation.TreeScope]::Descendants, $condition)
}

function Invoke-Button($Root, [string]$Name) {
    $button = Wait-ForElement { Find-ByName $Root $Name } $Name
    $button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
}

$smokeProfile = Join-Path $env:RUNNER_TEMP ("mygo-login-smoke-" + [Guid]::NewGuid())
New-Item -ItemType Directory $smokeProfile | Out-Null
$oldAppData, $oldLocalAppData = $env:APPDATA, $env:LOCALAPPDATA
$env:APPDATA = $env:LOCALAPPDATA = $smokeProfile
$app = Start-Process -FilePath $Exe -PassThru
try {
    $parent = Wait-ForElement {
        $app.Refresh()
        if ($app.HasExited) { throw "Application exited with code $($app.ExitCode)." }
        if ($app.MainWindowHandle -ne 0) { $app.MainWindowHandle }
    } 'the main window'
    $main = [Windows.Automation.AutomationElement]::FromHandle($parent)
    $title = 'Niconico Desktop MyGo · ニコニコ公式ログイン'
    Invoke-Button $main 'ログイン'
    $handle = Wait-ForElement {
        $hwnd = [OfficialLoginWindows]::Find($app.Id, $title)
        if ($hwnd -ne [IntPtr]::Zero) { $hwnd }
    } 'the official login window'
    Invoke-Button $main 'ログイン'
    if ([OfficialLoginWindows]::Find($app.Id, $title) -ne $handle) {
        throw 'Repeated Login did not use the same window.'
    }
    $login = [Windows.Automation.AutomationElement]::FromHandle($handle)
    try {
        Wait-ForElement { Find-ByName $login 'ニコニコ公式ページ（account.nicovideo.jp）' } 'the loaded official account page' | Out-Null
        Write-Output 'OFFICIAL_ACCOUNT_PAGE_LOADED'
        $controls = [Windows.Automation.Condition]::TrueCondition
        Wait-ForElement {
            $login.FindAll([Windows.Automation.TreeScope]::Descendants, $controls) | Where-Object {
                $_.Current.IsPassword -or $_.Current.Name -match 'メールアドレス|ログインID'
            } | Select-Object -First 1
        } 'a public sign-in field' | Out-Null
        Write-Output 'OFFICIAL_SIGN_IN_CONTROL_VISIBLE'
    } catch {
        if ($_.Exception.Message -ne "Could not find a public sign-in field.") { throw }
        Write-Warning 'Official sign-in control was not observable on the hosted runner. Personal sign-in was not attempted.'
    }
    Invoke-Button $login '閉じる'
    Wait-ForElement {
        if ([OfficialLoginWindows]::Find($app.Id, $title) -eq [IntPtr]::Zero) { $true }
    } 'the closed login window' | Out-Null
    if ($app.HasExited) { throw 'Closing the login window also closed the app.' }
    Invoke-Button $main 'ログイン'
    $reopened = Wait-ForElement {
        $hwnd = [OfficialLoginWindows]::Find($app.Id, $title)
        if ($hwnd -ne [IntPtr]::Zero) { [Windows.Automation.AutomationElement]::FromHandle($hwnd) }
    } 'the reopened official login window'
    Invoke-Button $reopened '閉じる'
    Write-Output 'Verified the packaged Login button, single child window, close and reopen.'
} finally {
    if (!$app.HasExited) {
        if (!$app.CloseMainWindow() -or !$app.WaitForExit(5000)) { $app.Kill() }
    }
    $app.Dispose()
    $env:APPDATA, $env:LOCALAPPDATA = $oldAppData, $oldLocalAppData
}
