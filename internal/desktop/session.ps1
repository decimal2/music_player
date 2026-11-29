$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$initError = $null
try {
    Add-Type -AssemblyName System.Runtime.WindowsRuntime
    $managerType = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager, Windows.Media, ContentType=WindowsRuntime]
    $propsType = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties, Windows.Media, ContentType=WindowsRuntime]
    $asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.IsGenericMethod -and
        $_.GetParameters().Count -eq 1 -and
        $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
    } | Select-Object -First 1
    if ($null -eq $asTask) { throw 'Windows Runtime 未提供 IAsyncOperation 的 AsTask 适配器' }
}
catch {
    $initError = $_.Exception.GetBaseException().Message
}

function Await-Result($operation, [Type] $type) {
    $task = $asTask.MakeGenericMethod($type).Invoke($null, @($operation))
    if (-not $task.Wait(3000)) { throw '等待 Windows 媒体服务超时' }
    return $task.GetAwaiter().GetResult()
}

function Get-QQState($manager, $operation) {
    $sessions = @($manager.GetSessions() | Where-Object { $_.SourceAppUserModelId -ieq 'QQMusic.exe' })
    if ($sessions.Count -eq 0) { throw '找不到 QQ 音乐媒体会话，请打开并登录桌面客户端，确认系统媒体控制可用' }
    if ($sessions.Count -gt 1) { throw '找到多个 QQ 音乐媒体会话，无法确定播放目标' }
    $session = $sessions[0]
    if ($operation -eq 'toggle') {
        switch ($session.GetPlaybackInfo().PlaybackStatus.ToString()) {
            'Playing' { $expected = 'Paused'; $accepted = Await-Result ($session.TryPauseAsync()) ([bool]) }
            'Paused'  { $expected = 'Playing'; $accepted = Await-Result ($session.TryPlayAsync()) ([bool]) }
            default   { throw '当前曲目未就绪，请先按回车点播' }
        }
        if (-not $accepted) { throw '客户端未接受暂停或继续请求' }
        $watch = [Diagnostics.Stopwatch]::StartNew()
        while ($session.GetPlaybackInfo().PlaybackStatus.ToString() -ne $expected) {
            if ($watch.ElapsedMilliseconds -ge 2000) { throw '请求已发送，媒体状态尚未改变' }
            Start-Sleep -Milliseconds 100
        }
    }
    $props = Await-Result ($session.TryGetMediaPropertiesAsync()) $propsType
    $info = $session.GetPlaybackInfo()
    $timeline = $session.GetTimelineProperties()
    [ordered]@{
        Title = [string]$props.Title
        Artist = [string]$props.Artist
        Status = $info.PlaybackStatus.ToString()
        PositionMS = [long]$timeline.Position.TotalMilliseconds
        DurationMS = [long]$timeline.EndTime.TotalMilliseconds - [long]$timeline.StartTime.TotalMilliseconds
    }
}

$manager = $null
while ($null -ne ($operation = [Console]::ReadLine())) {
    try {
        if ($null -ne $initError) { throw $initError }
        if ($null -eq $manager) {
            $manager = Await-Result ($managerType::RequestAsync()) $managerType
        }
        $reply = Get-QQState $manager $operation
    }
    catch {
        $manager = $null
        $reply = @{ Error = $_.Exception.GetBaseException().Message }
    }
    [Console]::WriteLine(($reply | ConvertTo-Json -Compress))
}
