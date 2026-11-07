# ============================================================
# webMine 服务启动/停止脚本
# 用法：
#   .\scripts\webmine.ps1 start       启动服务（构建前端 + 启动后端）
#   .\scripts\webmine.ps1 start -SkipBuild   启动服务（跳过前端构建）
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
    Push-Location $WebDir
    try {
        & npm run build 2>&1 | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Err "前端构建失败，请检查 web 目录下的报错信息"
            Pop-Location
            exit 1
        }
    } finally {
        Pop-Location
    }
    Write-OK "前端构建完成 -> $DistDir"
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
    if (-not (Test-Path $ExePath)) {
        Write-Err "未找到 $ExePath，请先执行 go build -o webmine-api.exe ./cmd/webmine-api"
        exit 1
    }

    # 前端构建（可跳过；dist 缺失时强制构建）
    if (-not $SkipBuild) {
        Invoke-FrontendBuild
    } elseif (-not (Test-Path (Join-Path $DistDir 'index.html'))) {
        Write-Step "dist 目录缺失，自动构建前端..."
        Invoke-FrontendBuild
    }

    Write-Step "启动后端服务（:8080 直供前端 + /api）..."
    # 清理大小写重复的 proxy 环境变量（否则 Start-Process 复制环境变量时崩溃）
    foreach ($k in @('HTTP_PROXY','http_proxy','HTTPS_PROXY','https_proxy','ALL_PROXY','all_proxy','NO_PROXY','no_proxy')) {
        Remove-Item "Env:$k" -ErrorAction SilentlyContinue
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
