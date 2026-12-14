#requires -Version 7.0
[CmdletBinding()]
param([switch]$StageOnly)

# 只构建已提交的本地版本。所有中间文件（包括 mygo 生成的 .syso）留在隔离目录。
$ErrorActionPreference = 'Stop'
if (-not $IsWindows) { throw '请在 Windows 上使用 PowerShell 7 运行此脚本。' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$previous = @{}
foreach ($name in 'GOPROXY','GOTOOLCHAIN','GOWORK','GOFLAGS','TMP','TEMP','GOTMPDIR','NETSHIFT_SHOTS','NETSHIFT_LIVE') {
    $previous[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

function Invoke-Checked {
    param([string]$Program, [string[]]$Arguments)
    & $Program @Arguments
    if ($LASTEXITCODE -ne 0) { throw "$Program $($Arguments -join ' ') 失败，退出码 $LASTEXITCODE" }
}

function Assert-Executable([string]$File, [bool]$Amd64) {
    $reader = [IO.BinaryReader]::new([IO.File]::OpenRead($File))
    try {
        if ($reader.ReadUInt16() -ne 0x5a4d) { throw "缺少 MZ 文件头：$File" }
        $reader.BaseStream.Position = 0x3c
        $offset = $reader.ReadUInt32()
        $reader.BaseStream.Position = $offset
        if ($reader.ReadUInt32() -ne 0x4550) { throw "缺少 PE 文件头：$File" }
        $machine = $reader.ReadUInt16()
        if ($Amd64 -and $machine -ne 0x8664) { throw "程序不是 amd64 架构：$File" }
    } finally { $reader.Dispose() }
}

Push-Location -LiteralPath $root
try {
    $commit = Invoke-Checked git @('rev-parse','--verify','HEAD')
    $changes = Invoke-Checked git @('status','--porcelain')
    if ($changes) { throw '工作树有未提交内容，已停止构建。' }
    $label = 'release-' + (Get-Date -Format 'yyyyMMdd-HHmmss-fff')
    Invoke-Checked git @('check-ignore','-q',".tmp/$label/source")
    Invoke-Checked git @('check-ignore','-q','build/windows-amd64/netshift.exe')
    $dest = Join-Path $root 'build/windows-amd64'
    if (!$StageOnly -and (Test-Path -LiteralPath $dest)) { throw "输出目录已存在，已保留原产物：$dest" }
    $work = (New-Item -ItemType Directory -Path ".tmp/$label").FullName
    $env:TMP = $env:TEMP = $env:GOTMPDIR = $work
    $env:GOPROXY = $env:GOWORK = 'off'
    $env:GOTOOLCHAIN = 'local'
    $env:GOFLAGS = '-mod=readonly'
    $env:NETSHIFT_SHOTS = $env:NETSHIFT_LIVE = ''
    $archive = Join-Path $work 'source.zip'
    $source = Join-Path $work 'source'
    Invoke-Checked git @('archive','--format=zip','-o',$archive,$commit)
    Expand-Archive -LiteralPath $archive -DestinationPath $source
    Push-Location -LiteralPath $source
    try {
        $cfg = Get-Content -LiteralPath 'mygo.json' -Raw | ConvertFrom-Json
        $version = $cfg.version
        if ($cfg.name -ne 'netshift' -or $version -notmatch '^\d+\.\d+\.\d+$') { throw '项目或版本信息无效' }
        # 与 mygo v0.7.4 的 makensis 查找次序对应。缺少编译器时停止，避免隐式下载。
        $mygo = Invoke-Checked go @('list','-m','-f','{{.Version}}','github.com/egoist/mygo')
        if ($mygo -ne 'v0.7.4') { throw "mygo 已更换版本，请复核 NSIS 查找规则：$mygo" }
        $cache = Join-Path $env:LOCALAPPDATA 'mygo/nsis-3.13'
        $nsis = @(
            (Get-Command makensis.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Source)
            "${env:ProgramFiles(x86)}\NSIS\makensis.exe"
            "$env:ProgramFiles\NSIS\makensis.exe"
            "$cache\Bin\makensis.exe"
            "$cache\makensis.exe"
        ) | Where-Object { $_ -and (Test-Path -LiteralPath $_ -PathType Leaf) } | Select-Object -First 1
        if (!$nsis) { throw '缺少本地 NSIS 编译器，未下载或安装任何组件。' }
        Write-Host "NetShift v$version | $commit | NSIS: $nsis"
        $skip = '^(TestLive.*|TestCaptureFrames|TestDeviceChangeInvalidatesDriverEntries|TestFanCounts|TestProbeLoopback|TestProbeTCPDirectListener)$'
        Invoke-Checked go @('test','-mod=readonly','-count=1','-timeout=180s','-skip',$skip,'./...')
        Invoke-Checked go @('vet','-mod=readonly','./...')
        Invoke-Checked go @('tool','mygo','vet','.')
        Invoke-Checked go @('tool','mygo','build','-platform','windows/amd64','-o','packages')
        $packageDir = Join-Path $source 'packages/windows-amd64'
        $app = Join-Path $packageDir 'netshift.exe'
        $setup = Join-Path $packageDir "netshift-setup-$version-amd64.exe"
        Assert-Executable $app $true
        Assert-Executable $setup $false
        $meta = [Diagnostics.FileVersionInfo]::GetVersionInfo($app)
        if ("$($meta.FileMajorPart).$($meta.FileMinorPart).$($meta.FileBuildPart)" -ne $version) {
            throw "程序文件版本不符：$($meta.FileVersion)，应为 $version"
        }
        $output = (New-Item -ItemType Directory -Path (Join-Path $work 'windows-amd64')).FullName
        $files = @("netshift-v$version.exe","netshift-setup-v$version-amd64.exe")
        [IO.File]::Copy($app, (Join-Path $output $files[0]), $false)
        [IO.File]::Copy($setup, (Join-Path $output $files[1]), $false)
        $hashes = foreach ($file in $files) {
            $sum = (Get-FileHash -Algorithm SHA256 -LiteralPath (Join-Path $output $file)).Hash
            "$sum  $file"
        }
        $hashes | Set-Content -LiteralPath (Join-Path $output 'SHA256SUMS.txt') -Encoding ascii
    } finally { Pop-Location }
    if (!$StageOnly) {
        if ((Invoke-Checked git @('rev-parse','HEAD')) -ne $commit -or (Invoke-Checked git @('status','--porcelain'))) {
            throw "构建期间源码变化，暂存结果保留在 $output"
        }
        [IO.Directory]::CreateDirectory((Split-Path $dest -Parent)) | Out-Null
        [IO.Directory]::Move($output,$dest)
        $output = $dest
    }
    Write-Host "输出：$output"
    $hashes
} finally {
    Pop-Location
    foreach ($item in $previous.GetEnumerator()) {
        [Environment]::SetEnvironmentVariable($item.Key, $item.Value, 'Process')
    }
}
