param([string]$Exe)
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes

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

$app = Start-Process -FilePath $Exe -PassThru
try {
    $mainWindow = Wait-ForElement {
        $app.Refresh()
        if ($app.HasExited) { throw "Demo exited with code $($app.ExitCode)." }
        if ($app.MainWindowHandle -ne 0) {
            [Windows.Automation.AutomationElement]::FromHandle($app.MainWindowHandle)
        }
    } 'the demo window'
    Invoke-Button $mainWindow '模擬ログインウィンドウを開く'
    $dialog = Wait-ForElement {
        $root = [Windows.Automation.AutomationElement]::RootElement
        $name = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty, 'MyGo 模擬認証')
        $pidCondition = [Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::ProcessIdProperty, $app.Id)
        $root.FindFirst([Windows.Automation.TreeScope]::Children, [Windows.Automation.AndCondition]::new($name, $pidCondition))
    } 'the native modal'
    $password = Wait-ForElement { Find-ByName $dialog 'パスワード' } 'the password field'
    if (!$password.Current.IsPassword) { throw 'The test password field is not masked.' }
    Invoke-Button $dialog '模擬ログイン'
    Wait-ForElement { Find-ByName $dialog '試験用の値と一致しません。入力内容を消去しました。' } 'the validation result' | Out-Null
    Invoke-Button $dialog '試験用の値を入力'
    Invoke-Button $dialog '模擬ログイン'
    Wait-ForElement { Find-ByName $mainWindow '模擬ログイン成功（試験用）' } 'the parent status' | Out-Null
    $app.Refresh()
    if ($app.Modules | Where-Object { $_.ModuleName -match 'webview2' }) {
        throw 'The demo process loaded WebView2.'
    }
    Write-Output 'Verified the native modal, masked password, validation, successful retry and parent status. No WebView2 module is loaded.'
} finally {
    if (!$app.HasExited) {
        $app.CloseMainWindow() | Out-Null
        if (!$app.WaitForExit(5000)) { $app.Kill() }
    }
    $app.Dispose()
}
