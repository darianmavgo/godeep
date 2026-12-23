# setup_qwen.ps1
# Sets up and launches Qwen Code CLI locally using Ollama (default: qwen3-coder:30b; pass -Model qwen3.5:9b for faster 9B)
# Tuned for 8 GB VRAM (RTX 5060) + 32 GB RAM: Flash Attention + q8_0 KV cache at 32K context.

param(
    [string]$ModelName = "qwen3-coder:30b"
)

$ContextLength = "32768"
$OllamaHost    = "http://127.0.0.1:11434"

Write-Host "==> Configuring environment variables..." -ForegroundColor Cyan

# 1. Optimize Ollama for 8 GB VRAM (100% GPU offload at 32K context) and persist for future sessions
$env:OLLAMA_FLASH_ATTENTION = "1"
$env:OLLAMA_KV_CACHE_TYPE   = "q8_0"
$env:OLLAMA_CONTEXT_LENGTH  = $ContextLength
[Environment]::SetEnvironmentVariable("OLLAMA_FLASH_ATTENTION", "1", "User")
[Environment]::SetEnvironmentVariable("OLLAMA_KV_CACHE_TYPE", "q8_0", "User")
[Environment]::SetEnvironmentVariable("OLLAMA_CONTEXT_LENGTH", $ContextLength, "User")

# 2. Point Qwen Code CLI to Ollama's OpenAI-compatible endpoint
$env:OPENAI_API_KEY  = "ollama"
$env:OPENAI_BASE_URL = "$OllamaHost/v1"
$env:OPENAI_MODEL    = $ModelName
[Environment]::SetEnvironmentVariable("OPENAI_API_KEY", "ollama", "User")
[Environment]::SetEnvironmentVariable("OPENAI_BASE_URL", "$OllamaHost/v1", "User")
[Environment]::SetEnvironmentVariable("OPENAI_MODEL", $ModelName, "User")

# 3. Verify Node.js / npm is available
if (-not (Get-Command npm -ErrorAction SilentlyContinue)) {
    Write-Error "npm is not installed or not in PATH. Install Node.js (LTS) from https://nodejs.org/ and re-run this script."
    exit 1
}

# 4. Install Qwen Code CLI globally if `qwen` is missing
if (-not (Get-Command qwen -ErrorAction SilentlyContinue)) {
    Write-Host "==> 'qwen' CLI not found. Installing @qwen-code/qwen-code globally..." -ForegroundColor Yellow
    npm install -g @qwen-code/qwen-code
    if ($LASTEXITCODE -ne 0) {
        Write-Error "Failed to install @qwen-code/qwen-code."
        exit 1
    }
} else {
    Write-Host "==> 'qwen' CLI is already installed." -ForegroundColor Green
}

# 5. Check if Ollama is installed
if (-not (Get-Command ollama -ErrorAction SilentlyContinue)) {
    Write-Error "Ollama is not installed or not in PATH."
    exit 1
}

# 6. Check if Ollama server is running; if not, start it in the background with the 32K context length
$ollamaRunning = $false
try {
    $null = Invoke-RestMethod -Uri "$OllamaHost/api/tags" -Method Get -TimeoutSec 2 -ErrorAction Stop
    $ollamaRunning = $true
    Write-Host "==> Ollama server is already running." -ForegroundColor Green
    Write-Host "    (Note: If it was started without OLLAMA_CONTEXT_LENGTH=$ContextLength, restart Ollama to apply it.)" -ForegroundColor DarkGray
} catch {
    Write-Host "==> Starting 'ollama serve' in a background window with Flash Attention + q8_0 KV cache + $ContextLength context..." -ForegroundColor Yellow
    Start-Process powershell -ArgumentList "-NoExit", "-Command", "`$env:OLLAMA_FLASH_ATTENTION='1'; `$env:OLLAMA_KV_CACHE_TYPE='q8_0'; `$env:OLLAMA_CONTEXT_LENGTH='$ContextLength'; ollama serve" -WindowStyle Minimized

    # Wait up to 15 seconds for the server to become ready
    for ($i = 0; $i -lt 15; $i++) {
        Start-Sleep -Seconds 1
        try {
            $null = Invoke-RestMethod -Uri "$OllamaHost/api/tags" -Method Get -TimeoutSec 2 -ErrorAction Stop
            $ollamaRunning = $true
            break
        } catch {
            # Still starting...
        }
    }

    if (-not $ollamaRunning) {
        Write-Error "Ollama server did not respond in time at $OllamaHost."
        exit 1
    }
    Write-Host "==> Ollama server is ready." -ForegroundColor Green
}

# 7. Ensure the model is available locally
$installedModels = ollama list | Out-String
if ($installedModels -notmatch [regex]::Escape($ModelName)) {
    Write-Host "==> Model '$ModelName' not found locally. Pulling it now..." -ForegroundColor Yellow
    ollama pull $ModelName
} else {
    Write-Host "==> Model '$ModelName' is already available." -ForegroundColor Green
}

# 8. Launch Qwen Code CLI in the current directory
Write-Host "==> Launching qwen with $ModelName (context: $ContextLength)..." -ForegroundColor Cyan
qwen --auth-type openai --model $ModelName
