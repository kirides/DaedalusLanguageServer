@ECHO OFF

set "GOOS=darwin"

set "GOARCH=arm64"
REM Go does not record the build date, so it is built in
for /f %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')"') do set "BUILD_TIME=%%i"

echo Building executable for %GOARCH%
go build -o DaedalusLanguageServer_darwin.arm64 -ldflags "-extldflags ^"-static^" -s -w -X main.buildTime=%BUILD_TIME%" ./cmd/DaedalusLanguageServer/

set "GOARCH=amd64"
echo Building executable for %GOARCH%
go build -o DaedalusLanguageServer_darwin.x64 -ldflags "-extldflags ^"-static^" -s -w -X main.buildTime=%BUILD_TIME%" ./cmd/DaedalusLanguageServer/
