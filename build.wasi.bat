@ECHO OFF
REM Builds a single, platform independent WebAssembly (WASI preview 1) module.
REM It runs in any WASI runtime, see README.md for how to start it.
set "GOOS=wasip1"
set "GOARCH=wasm"

REM there is no way to find the build date at runtime, so it is built in
for /f %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')"') do set "BUILD_TIME=%%i"

echo Building WebAssembly module
go build -o DaedalusLanguageServer.wasm -ldflags "-s -w -X main.buildTime=%BUILD_TIME%" ./cmd/DaedalusLanguageServer/
