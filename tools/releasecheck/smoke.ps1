param([string]$Exe, [string]$ExpectedTitle)
$ErrorActionPreference = 'Stop'
$oldAppData = $env:APPDATA
$oldLocalAppData = $env:LOCALAPPDATA
$smokeProfile = Join-Path $env:RUNNER_TEMP ("mygo-package-smoke-" + [Guid]::NewGuid())
New-Item -ItemType Directory $smokeProfile | Out-Null
$env:APPDATA = $smokeProfile
$env:LOCALAPPDATA = $smokeProfile
$app = $null
try {
  $app = Start-Process -FilePath $Exe -PassThru
  $elapsed = [Diagnostics.Stopwatch]::StartNew()
  do {
    Start-Sleep -Milliseconds 100
    $app.Refresh()
    if ($app.HasExited) { throw "The packaged application exited with code $($app.ExitCode)." }
  } until ($app.MainWindowTitle -ceq $ExpectedTitle -or $elapsed.Elapsed.TotalSeconds -ge 15)
  if ($app.MainWindowTitle -cne $ExpectedTitle) { throw 'The expected packaged application window did not open.' }
  Write-Output "Started the extracted application and verified its title: $($app.MainWindowTitle)"
  # Drive the packaged controls in the isolated profile. Limit all top-level
  # lookups to this process, including when several copies are running.
  Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
  $main = [Windows.Automation.AutomationElement]::FromHandle($app.MainWindowHandle)
  $settingsCondition = [Windows.Automation.AndCondition]::new(
    [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ProcessIdProperty, [int]$app.Id),
    [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, 'Niconico Desktop MyGo · 設定'))
  function Wait-SettingsCount([int]$Count) {
    $elapsed = [Diagnostics.Stopwatch]::StartNew()
    do {
      $windows = [Windows.Automation.AutomationElement]::RootElement.FindAll([Windows.Automation.TreeScope]::Children, $settingsCondition)
      if ($windows.Count -eq $Count) {
        if ($Count -eq 1) { return $windows[0] }
        return
      }
      Start-Sleep -Milliseconds 100
    } while ($elapsed.Elapsed.TotalSeconds -lt 10)
    throw "Expected $Count settings windows, found $($windows.Count)."
  }
  function Get-AppControl($Root, [string]$Label) {
    $condition = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, $Label)
    $elapsed = [Diagnostics.Stopwatch]::StartNew()
    do {
      $control = $Root.FindFirst([Windows.Automation.TreeScope]::Descendants, $condition)
      if ($null -ne $control) { return $control }
      Start-Sleep -Milliseconds 100
    } while ($elapsed.Elapsed.TotalSeconds -lt 10)
    throw "Could not find $Label."
  }
  function Invoke-AppControl($Root, [string]$Label) {
    $button = Get-AppControl $Root $Label
    $button.GetCurrentPattern([Windows.Automation.InvokePattern]::Pattern).Invoke()
  }
  Invoke-AppControl $main '設定'
  $settings = Wait-SettingsCount 1
  Get-AppControl $settings '今後の履歴を記録' | Out-Null
  # Invoke queues a click. The existing settings HWND already satisfies a
  # count of one, so wait for a subsequent main-window update before
  # checking reuse and closing it. Otherwise a pending Show can reopen it.
  Invoke-AppControl $main '設定'
  Invoke-AppControl $main '例：初音ミクを検索欄に入れる'
  $field = Get-AppControl $main 'キーワード、タグ、動画IDまたはURL'
  $timer = [Diagnostics.Stopwatch]::StartNew()
  $pattern = $field.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern)
  while ($pattern.Current.Value -cne '初音ミク' -and $timer.Elapsed.TotalSeconds -lt 10) {
    Start-Sleep -Milliseconds 100
  }
  if ($pattern.Current.Value -cne '初音ミク') {
    throw 'The main search field was not usable with Settings open.'
  }
  if ((Wait-SettingsCount 1).Current.NativeWindowHandle -ne $settings.Current.NativeWindowHandle) {
    throw 'Repeated Settings did not use the same window.'
  }
  Write-Output 'Verified search with the original settings window open.'
  Invoke-AppControl $settings '閉じる'
  Wait-SettingsCount 0
  Invoke-AppControl $main '設定'
  $settings = Wait-SettingsCount 1
  Get-AppControl $settings '今後の履歴を記録' | Out-Null
  Write-Output 'Verified settings reopened.'
  Invoke-AppControl $settings '閉じる'
  Wait-SettingsCount 0
  Write-Output 'Verified separate settings window, search input, window reuse, close and reopen.'
  if (!$app.CloseMainWindow() -or !$app.WaitForExit(10000) -or $app.ExitCode -ne 0) {
    throw 'The packaged application did not close cleanly.'
  }
} finally {
  if ($null -ne $app) {
    if (!$app.HasExited) { $app.Kill(); $app.WaitForExit(5000) | Out-Null }
    $app.Dispose()
  }
  $env:APPDATA = $oldAppData
  $env:LOCALAPPDATA = $oldLocalAppData
}
