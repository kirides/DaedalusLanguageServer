@ECHO OFF
set "GOARCH=386"
set "UPX_PARAMS=-9 --lzma --strip-relocs=0"

REM Go does not record the build date, so it is built in
for /f %%i in ('powershell -NoProfile -Command "[DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')"') do set "BUILD_TIME=%%i"

echo Building executable for %GOARCH%
go build -o DaedalusLanguageServer.exe -ldflags "-s -w -X main.buildTime=%BUILD_TIME%" ./cmd/DaedalusLanguageServer/

EXIT /B

DEL DaedalusLanguageServer_upx.exe
echo Compressing binary using UXP
upx.exe -o"DaedalusLanguageServer_upx.exe" %UPX_PARAMS% DaedalusLanguageServer.exe
