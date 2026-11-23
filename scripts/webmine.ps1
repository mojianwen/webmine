# ============================================================
# webMine 服务启动/停止脚本
# 用法：
#   .\scripts\webmine.ps1 start       启动服务（按需构建前后端 + 启动后端）
#   .\scripts\webmine.ps1 start -SkipBuild   启动服务（跳过前后端构建）
#   .\scripts\webmine.ps1 stop        停止服务
#   .\scripts\webmine.ps1 restart     重启服务
#   .\scripts\webmine.ps1 status      查看运行状态
# 双击 scripts\start.bat 亦可快速启动
# ============================================================

param(
    [Parameter(Position = 0)]
    [ValidateSet('start', 'stop', 'restart', 'status')]
    [string]$Action = 'start',
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8

# ---- 路径与配置 ----
$ScriptDir   = Split-Path -Parent $MyInvocation.MyCommand.Path
$RootDir     = Split-Path -Parent $ScriptDir
$ExePath     = Join-Path $RootDir 'webmine-api.exe'
$WebDir      = Join-Path $RootDir 'web'
$DistDir     = Join-Path $WebDir 'dist'
$PidFile     = Join-Path $RootDir '.webmine.pid'
$LogFile     = Join-Path $RootDir 'webmine.log'
$ErrFile     = Join-Path $RootDir 'webmine.err.log'
$Port        = 8080
$Url         = "http://localhost:$Port"

function Write-Step([string]$msg)  { Write-Host "[webMine] $msg" -ForegroundColor Cyan }
function Write-OK([string]$msg)    { Write-Host "[webMine] $msg" -ForegroundColor Green }
function Write-Err([string]$msg)   { Write-Host "[webMine] $msg" -ForegroundColor Red }

# ---- 调用原生命令（统一入口）----
# 为什么必须有这一层：
#   PowerShell 5.1 里 `& exe 2>&1` 会把 stderr 的**每一行**包装成 ErrorRecord，
#   而本脚本是 $ErrorActionPreference='Stop' —— 于是只要外部工具往 stderr 写一行
#   **警告**（vite 的 chunk 体积提示、npm warn、go 的 deprecation），脚本立刻以
#   "NativeCommandError" 中止，看起来像构建失败，其实 $LASTEXITCODE 是 0。
#   （2026-11-10 真事故：引入 three 后 vite 警告 688 kB 超阈值，启动直接断在这一步。）
# 解法：
#   ① 只在这一个函数里把策略临时降为 Continue（stderr 变成"打印后继续"，不再终止）；
#   ② 用 `| ForEach-Object { "$_" }` 把 ErrorRecord 统一转成字符串，输出可安全打印/落日志；
#   ③ 成败**只认 $LASTEXITCODE**——这才是唯一可信的判据，不能靠"有没有报错文本"猜；
#   ④ 参数用数组传（不拼命令行字符串），天然免疫路径空格与引号转义问题。
function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [string[]]$Arguments = @(),
        [string]$WorkDir = $RootDir
    )
    $prev = $ErrorActionPreference
    $ErrorActionPreference = 'Continue'
    Push-Location $WorkDir
    try {
        $output = @(& $FilePath @Arguments 2>&1 | ForEach-Object { "$_" })
        $code = $LASTEXITCODE
    } finally {
        Pop-Location
        $ErrorActionPreference = $prev
    }
    return [pscustomobject]@{ Code = $code; Output = $output }
}

# 打印输出尾部：失败时别只给一句"请检查报错信息"（那种提示等于没有提示）
function Write-Tail($lines, [int]$count = 30) {
    $arr = @($lines)
    if ($arr.Count -eq 0) {
        Write-Host "（命令没有任何输出）" -ForegroundColor DarkGray
        return
    }
    if ($arr.Count -gt $count) {
        Write-Host "……（共 $($arr.Count) 行，只显示最后 $count 行）" -ForegroundColor DarkGray
        $start = $arr.Count - $count
        $arr = $arr[$start..($arr.Count - 1)]
    }
    $arr | ForEach-Object { Write-Host $_ }
}

# ---- 从 pid 文件读取运行中的进程（校验是否真存活）----
function Get-RunningPid {
    if (-not (Test-Path $PidFile)) { return $null }
    $pidValue = (Get-Content $PidFile -Raw -ErrorAction SilentlyContinue).Trim()
    if ([string]::IsNullOrWhiteSpace($pidValue)) { return $null }
    try {
        $proc = Get-Process -Id ([int]$pidValue) -ErrorAction SilentlyContinue
        if ($null -eq $proc) { return $null }
        return [int]$pidValue
    } catch { return $null }
}

# ---- 通过端口反查占用进程 ----
function Get-PortOwnerPid {
    $conn = Get-NetTCPConnection -LocalPort $Port -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($null -eq $conn) { return $null }
    return [int]$conn.OwningProcess
}

# ---- 构建前端 ----
function Invoke-FrontendBuild {
    if (-not (Test-Path (Join-Path $WebDir 'package.json'))) {
        Write-Err "前端目录不存在：$WebDir"
        exit 1
    }
    Write-Step "构建前端（npm run build）..."
    $r = Invoke-Native -FilePath 'npm' -Arguments @('run', 'build') -WorkDir $WebDir
    if ($r.Code -ne 0) {
        Write-Err "前端构建失败（exit $($r.Code)），输出如下："
        Write-Tail $r.Output 30
        exit 1
    }
    Write-OK "前端构建完成 -> $DistDir"
}

# ---- 判断后端二进制是否过期 ----
# 为什么需要这个：start 只重建前端 dist，不重建 exe。改了 Go 代码后
# 新前端 + 旧后端会导致新接口 404，界面只显示"业务处理失败"，很难往版本错配方向想。
function Get-BackendStale {
    if (-not (Test-Path $ExePath)) { return $true }
    $exeTime = (Get-Item $ExePath).LastWriteTimeUtc
    foreach ($d in @('cmd', 'internal', 'pkg')) {
        $dir = Join-Path $RootDir $d
        if (-not (Test-Path $dir)) { continue }
        $newer = Get-ChildItem -Path $dir -Recurse -Filter *.go -File -ErrorAction SilentlyContinue |
            Where-Object { $_.LastWriteTimeUtc -gt $exeTime } | Select-Object -First 1
        if ($newer) { return $true }
    }
    foreach ($f in @('go.mod', 'go.sum')) {
        $fp = Join-Path $RootDir $f
        if ((Test-Path $fp) -and ((Get-Item $fp).LastWriteTimeUtc -gt $exeTime)) { return $true }
    }
    return $false
}

# ---- 构建后端 ----
function Invoke-BackendBuild {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        if (Get-BackendStale) {
            Write-Err "后端源码比 webmine-api.exe 新，但找不到 go 命令，无法自动编译"
            Write-Err "请手动执行：go build -o webmine-api.exe ./cmd/webmine-api"
            exit 1
        }
        return
    }
    Write-Step "构建后端（go build）..."
    $r = Invoke-Native -FilePath 'go' -Arguments @('build', '-o', $ExePath, './cmd/webmine-api') -WorkDir $RootDir
    if ($r.Code -ne 0) {
        Write-Err "后端编译失败（exit $($r.Code)），请按下面的报错修复："
        Write-Tail $r.Output 40
        exit 1
    }
    Write-OK "后端构建完成 -> $ExePath"
}

# ---- 应用数据库迁移 ----
# 为什么需要这个：后端启动时有强校验（数据库版本号必须等于代码里的
# RequiredSchemaVersion），版本落后就打印一行日志直接退出——而那个进程是
# 隐藏窗口，表现出来只有"服务启动超时"，真正的错误躺在 webmine.err.log 里。
# 迁移本身是幂等的（golang-migrate 只跑未应用的那几步），所以每次启动跑一遍。
function Invoke-Migrations {
    $cli = Join-Path $RootDir 'webmine-cli.exe'
    if (-not (Test-Path $cli)) {
        Write-Step "未找到 webmine-cli.exe，跳过自动迁移"
        return
    }
    Write-Step "应用数据库迁移（webmine-cli migrate up）..."
    $r = Invoke-Native -FilePath $cli -Arguments @('migrate', 'up') -WorkDir $RootDir
    if ($r.Code -ne 0) {
        Write-Err "数据库迁移失败（exit $($r.Code)），服务不会启动。请按下面的报错修复："
        Write-Tail $r.Output 30
        exit 1
    }
    $r.Output | ForEach-Object { Write-Host $_ }
}

# ---- 启动 ----
function Start-Service {
    $running = Get-RunningPid
    if ($running) {
        Write-Err "服务已在运行（PID $running），访问 $Url"
        Write-Err "如需重启请执行 .\scripts\webmine.ps1 restart"
        return
    }
    $portOwner = Get-PortOwnerPid
    if ($portOwner) {
        Write-Err "端口 $Port 已被进程 $portOwner 占用，请先释放端口"
        return
    }

    # 前端构建（可跳过；dist 缺失时强制构建）
    if (-not $SkipBuild) {
        Invoke-FrontendBuild
    } elseif (-not (Test-Path (Join-Path $DistDir 'index.html'))) {
        Write-Step "dist 目录缺失，自动构建前端..."
        Invoke-FrontendBuild
    }

    # 后端二进制：源码或 exe 缺失时重编（否则新前端会打到旧后端，新接口 404）
    if (-not $SkipBuild) {
        if (Get-BackendStale) { Invoke-BackendBuild } else { Write-OK "后端二进制已是最新" }
    } elseif (Get-BackendStale) {
        Write-Err "警告：后端源码比 webmine-api.exe 新，但 -SkipBuild 已跳过编译——新接口可能返回 404"
    }

    # 数据库版本必须跟上代码：落后时后端会打印一行日志就退出，表现为"启动超时"
    Invoke-Migrations

    Write-Step "启动后端服务（:8080 直供前端 + /api）..."
    # 清理大小写重复的 proxy 环境变量（否则 Start-Process 复制环境变量时崩溃）
    # 注意：变量不存在时 Remove-Item 会被安全层以 SAFE_DELETE_FAIL_CLOSED **终止性**抛出
    # （-ErrorAction SilentlyContinue 拦不住），在 $ErrorActionPreference='Stop' 下会把整个启动流程打断。
    # 所以先判存在、再 try/catch，清理只是"顺手"，绝不能成为启动的前置条件。
    foreach ($k in @('HTTP_PROXY','http_proxy','HTTPS_PROXY','https_proxy','ALL_PROXY','all_proxy','NO_PROXY','no_proxy')) {
        if (-not (Test-Path "Env:$k")) { continue }
        try { Remove-Item "Env:$k" -Force -ErrorAction Stop } catch { Write-Step "代理变量 $k 未清理（忽略）：$($_.Exception.Message)" }
    }
    $proc = Start-Process -FilePath $ExePath -WorkingDirectory $RootDir -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput $LogFile -RedirectStandardError $ErrFile
    $proc.Id | Set-Content -Path $PidFile -NoNewline

    # 等待就绪（最多 15 秒）
    $ready = $false
    for ($i = 0; $i -lt 15; $i++) {
        Start-Sleep -Milliseconds 500
        try {
            $resp = Invoke-WebRequest -Uri "$Url/health" -UseBasicParsing -TimeoutSec 2 -ErrorAction SilentlyContinue
            if ($resp.StatusCode -eq 200) { $ready = $true; break }
        } catch { }
    }

    if ($ready) {
        Write-OK "服务启动成功！"
        Write-OK "访问地址：$Url"
        Write-OK "演示账号：demo / 123456"
    } else {
        Write-Err "服务启动超时，请查看日志：$LogFile"
        # 进程是隐藏窗口，真正的失败原因（配置校验、数据库版本、端口冲突）
        # 全在错误日志里；不主动打出来，使用者只能对着一个空日志发愣。
        if ((Test-Path $ErrFile) -and (Get-Item $ErrFile).Length -gt 0) {
            Write-Err "错误日志最后 10 行："
            Get-Content $ErrFile -Tail 10 -Encoding UTF8 | ForEach-Object { Write-Host "  $_" -ForegroundColor DarkYellow }
        }
        Write-Err "服务进程（PID $($proc.Id)）可能已退出，如需清理请执行 .\scripts\webmine.ps1 stop"
        exit 1
    }
}

# ---- 停止 ----
function Stop-Service {
    $running = Get-RunningPid
    if (-not $running) {
        # pid 文件失效，但端口可能还被占用，尝试按端口反查
        $owner = Get-PortOwnerPid
        if ($owner) {
            Write-Step "按端口反查到进程 PID $owner，停止中..."
            try { Stop-Process -Id $owner -Force -ErrorAction SilentlyContinue } catch { }
            Write-OK "服务已停止"
        } else {
            Write-Step "服务未在运行"
        }
        if (Test-Path $PidFile) { Remove-Item $PidFile -Force -ErrorAction SilentlyContinue }
        return
    }
    Write-Step "停止服务（PID $running）..."
    try { Stop-Process -Id $running -Force -ErrorAction SilentlyContinue } catch { }
    Start-Sleep -Milliseconds 500
    if (Test-Path $PidFile) { Remove-Item $PidFile -Force -ErrorAction SilentlyContinue }
    Write-OK "服务已停止"
}

# ---- 状态 ----
function Show-Status {
    $running = Get-RunningPid
    if (-not $running) {
        $owner = Get-PortOwnerPid
        if ($owner) {
            Write-OK "端口 $Port 被进程 $owner 占用（可能服务运行中但 pid 文件丢失）"
            return
        }
        Write-Step "服务未运行"
        return
    }
    Write-OK "服务运行中（PID $running）"
    Write-OK "访问地址：$Url"
    try {
        $resp = Invoke-WebRequest -Uri "$Url/health" -UseBasicParsing -TimeoutSec 3
        Write-OK "健康检查：$($resp.Content)"
    } catch {
        Write-Err "健康检查失败：端口占用但无响应"
    }
}

# ---- 主流程 ----
switch ($Action) {
    'start'   { Start-Service }
    'stop'    { Stop-Service }
    'restart' { Stop-Service; Start-Service }
    'status'  { Show-Status }
}
