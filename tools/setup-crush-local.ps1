# setup-crush-local.ps1
# Sets up and launches Charm's Crush (Go) locally using Ollama + qwen3:8b

$ModelName     = "qwen3:8b"
$ContextLength = "32768"
$OllamaHost    = "http://localhost:11434"

# 1. Install Crush via Go if not already in PATH
if (-not (Get-Command crush -ErrorAction SilentlyContinue)) {
    if (Get-Command go -ErrorAction SilentlyContinue) {
        Write-Host "==> Installing Crush via 'go install'..." -ForegroundColor Yellow
        go install github.com/charmbracelet/crush@latest
    } else {
        Write-Host "==> Go not found; installing Crush via winget..." -ForegroundColor Yellow
        winget install charmbracelet.crush
    }
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Failed to install Crush."
        exit 1
    }
} else {
    Write-Host "==> Crush is already installed." -ForegroundColor Green
}

# 2. Configure Crush to auto-discover Ollama models in ~/.config/crush/crushrc
$crushConfigDir  = Join-Path $env:USERPROFILE ".config\crush"
$crushConfigPath = Join-Path $crushConfigDir "crushrc"
New-Item -ItemType Directory -Force -Path $crushConfigDir | Out-Null

$ollamaLine = 'provider add ollama --type ollama --base-url "http://localhost:11434/v1/"'
if (-not (Test-Path $crushConfigPath) -or -not (Select-String -Path $crushConfigPath -SimpleMatch "provider add ollama" -Quiet)) {
    Add-Content -Path $crushConfigPath -Value "`n$ollamaLine"
    Write-Host "==> Added Ollama provider to $crushConfigPath" -ForegroundColor Green
}

# 3. Set Ollama context length for this session and future user sessions
$env:OLLAMA_CONTEXT_LENGTH = $ContextLength
[Environment]::SetEnvironmentVariable("OLLAMA_CONTEXT_LENGTH", $ContextLength, "User")

# 4. Ensure Ollama server is running
$ollamaRunning = $false
try {
    $null = Invoke-RestMethod -Uri "$OllamaHost/api/tags" -Method Get -TimeoutSec 2 -ErrorAction Stop
    $ollamaRunning = $true
    Write-Host "==> Ollama server is already running." -ForegroundColor Green
} catch {
    Write-Host "==> Starting 'ollama serve' with OLLAMA_CONTEXT_LENGTH=$ContextLength..." -ForegroundColor Yellow
    Start-Process powershell -ArgumentList "-NoExit", "-Command", "`$env:OLLAMA_CONTEXT_LENGTH='$ContextLength'; ollama serve" -WindowStyle Minimized

    for ($i = 0; $i -lt 15; $i++) {
        Start-Sleep -Seconds 1
        try {
            $null = Invoke-RestMethod -Uri "$OllamaHost/api/tags" -Method Get -TimeoutSec 2 -ErrorAction Stop
            $ollamaRunning = $true
            break
        } catch { }
    }
    if (-not $ollamaRunning) {
        Write-Error "Ollama server did not start in time."
        exit 1
    }
}

# 5. Launch Crush in the current directory
Write-Host "==> Launching Crush (press Ctrl+L inside to pick $ModelName)..." -ForegroundColor Cyan
crush
