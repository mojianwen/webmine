# 本地 CI 自检（等价于 .github/workflows/ci.yml 的 4 个 job，不需要 Docker / 不需要 GitHub）
#
# 用法（在仓库根目录）：
#   powershell -ExecutionPolicy Bypass -File scripts\ci-check.ps1
#
# 可选：先设置 $env:WEBMINE_TEST_DSN 指向一个「库名含 test」的 PostgreSQL，
#       就会额外跑迁移 up/down 集成测试（会 DROP SCHEMA public，别指正式库）。
#
# 注意：本机未安装 golangci-lint，第 2 步会自动跳过并提示；判据⑤由第 3 步的
#       go test ./internal/arch 强制执行，不依赖外部 linter。

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root

$results = New-Object System.Collections.ArrayList

function Step {
    param([string]$Name, [scriptblock]$Action)
    Write-Host ""
    Write-Host "==> $Name" -ForegroundColor Cyan
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    try {
        & $Action
        $sw.Stop()
        [void]$results.Add([pscustomobject]@{ Step = $Name; Result = 'PASS'; Seconds = [math]::Round($sw.Elapsed.TotalSeconds, 1) })
        Write-Host "<== PASS ($([math]::Round($sw.Elapsed.TotalSeconds,1))s)" -ForegroundColor Green
    } catch {
        $sw.Stop()
        [void]$results.Add([pscustomobject]@{ Step = $Name; Result = 'FAIL'; Seconds = [math]::Round($sw.Elapsed.TotalSeconds, 1) })
        Write-Host "<== FAIL: $($_.Exception.Message)" -ForegroundColor Red
    }
}

function Skip {
    param([string]$Name, [string]$Reason)
    [void]$results.Add([pscustomobject]@{ Step = $Name; Result = 'SKIP'; Seconds = 0 })
    Write-Host "==> $Name 跳过：$Reason" -ForegroundColor Yellow
}

# 1 后端编译
Step 'go build ./...' {
    & go build ./...
    if ($LASTEXITCODE -ne 0) { throw "go build 退出码 $LASTEXITCODE" }
}

# 2 后端 vet
Step 'go vet ./...' {
    & go vet ./...
    if ($LASTEXITCODE -ne 0) { throw "go vet 退出码 $LASTEXITCODE" }
}

# 3 后端单测（含 internal/arch 分层校验 = 判据⑤）
# -p 1：internal/platform 的迁移测试会 DROP SCHEMA 再 down 到底，
#       internal/project 的集成测试写同一个测试库。两个包并发跑必然互相踩，
#       所以这里显式串行（不带 DSN 时多花几秒，换的是结果可复现）。
Step 'go test ./...（含分层依赖校验）' {
    & go test ./... -count=1 -p 1
    if ($LASTEXITCODE -ne 0) { throw "go test 退出码 $LASTEXITCODE" }
}

# 4 golangci-lint（可选）
if (Get-Command golangci-lint -ErrorAction SilentlyContinue) {
    Step 'golangci-lint run' {
        & golangci-lint run --timeout=5m
        if ($LASTEXITCODE -ne 0) { throw "golangci-lint 退出码 $LASTEXITCODE" }
    }
} else {
    Skip 'golangci-lint run' '本机未安装 golangci-lint（CI 里会跑，用 v1.62.2）'
}

# 5 迁移集成测试（可选，需真实 PostgreSQL）
if ($env:WEBMINE_TEST_DSN) {
    Step '迁移 up/down 集成测试' {
        & go test ./internal/platform/ -run TestMigrateUpDown -v -count=1
        if ($LASTEXITCODE -ne 0) { throw "迁移集成测试退出码 $LASTEXITCODE" }
    }
} else {
    Skip '迁移 up/down 集成测试' '未设置 WEBMINE_TEST_DSN（CI 里由 postgres service 提供）'
}

# 6 前端 lint
Step 'npm run lint' {
    Push-Location (Join-Path $root 'web')
    try {
        & npm run lint
        if ($LASTEXITCODE -ne 0) { throw "eslint 退出码 $LASTEXITCODE" }
    } finally { Pop-Location }
}

# 7 前端单测
Step 'npm run test' {
    Push-Location (Join-Path $root 'web')
    try {
        & npm run test
        if ($LASTEXITCODE -ne 0) { throw "vitest 退出码 $LASTEXITCODE" }
    } finally { Pop-Location }
}

# 8 前端构建
Step 'npm run build' {
    Push-Location (Join-Path $root 'web')
    try {
        & npm run build
        if ($LASTEXITCODE -ne 0) { throw "vite build 退出码 $LASTEXITCODE" }
    } finally { Pop-Location }
}

Write-Host ""
Write-Host "================ 汇总 ================" -ForegroundColor Cyan
$results | Format-Table -AutoSize | Out-String | Write-Host

$failed = @($results | Where-Object { $_.Result -eq 'FAIL' })
if ($failed.Count -gt 0) {
    Write-Host "有 $($failed.Count) 项失败，详见上方输出。" -ForegroundColor Red
    exit 1
}
Write-Host "全部通过。" -ForegroundColor Green
exit 0
