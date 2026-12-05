@echo off
setlocal enabledelayedexpansion

echo ===================================================
echo   FlashMusic Windows Official Build Pipeline
echo ===================================================

cd /d "%~dp0\.."

:: 1. Terminate any running FlashMusic instances
taskkill /F /IM FlashMusic.exe >nul 2>&1

:: 2. Verify prerequisites
if not exist "mygo.json" (
    echo [ERROR] mygo.json not found in %CD%!
    exit /b 1
)

if not exist "resources\icon.png" (
    echo [ERROR] resources\icon.png not found!
    exit /b 1
)

:: 3. Clean root, bin, and build from accidental stray executables
if exist "FlashMusic.exe" del /f /q "FlashMusic.exe"
if exist "netease-music-mygo.exe" del /f /q "netease-music-mygo.exe"
if exist "bin\FlashMusic.exe" del /f /q "bin\FlashMusic.exe"
for /d %%i in ("build\.old*") do rmdir /s /q "%%i" 2>nul
for /d %%i in ("build\.staging*") do rmdir /s /q "%%i" 2>nul
if exist "build\windows-amd64" rmdir /s /q "build\windows-amd64" 2>nul
if exist "release" rmdir /s /q "release" 2>nul
if exist "dist" rmdir /s /q "dist" 2>nul

:: 4. Run official MyGo build pipeline strictly in repository root
echo [*] Executing: go tool mygo build -platform windows/amd64 ...
go tool mygo build -platform windows/amd64
if %errorlevel% neq 0 (
    echo [ERROR] Build failed with exit code %errorlevel%!
    exit /b %errorlevel%
)

:: 5. Verify outputs
if exist "resources\windows-amd64\node-agent" (
    xcopy /E /I /Y "resources\windows-amd64\node-agent" "build\windows-amd64\node-agent" >nul
)
if exist "resources\windows-amd64\livekit" (
    xcopy /E /I /Y "resources\windows-amd64\livekit" "build\windows-amd64\livekit" >nul
)
if exist "resources\windows-amd64\libmpv-2.dll" (
    copy /Y "resources\windows-amd64\libmpv-2.dll" "build\windows-amd64\libmpv-2.dll" >nul
)
if exist "build\windows-amd64\FlashMusic.exe" (
    echo.
    echo ===================================================
    echo   [SUCCESS] Build completed successfully!
    echo   - Executable: build\windows-amd64\FlashMusic.exe
    for %%f in ("build\windows-amd64\flashmusic-setup-*-amd64.exe") do (
        echo   - Installer:  %%f
        powershell -NoProfile -Command "Compress-Archive -LiteralPath '%%~ff' -DestinationPath '%%~dpnf.zip' -Force"
        if exist "%%~dpnf.zip" (
            echo   - Zip Bundle: %%~dpnf.zip
        )
    )
    if exist "build\windows-amd64\update-windows-amd64.json" (
        echo   - Update Feed: build\windows-amd64\update-windows-amd64.json
    )
    for %%f in ("build\windows-amd64\flashmusic-*-windows-amd64.tar.gz") do (
        echo   - Update Archive: %%f
    )
    echo ===================================================
) else (
    echo [ERROR] Output binary build\windows-amd64\FlashMusic.exe was not created!
    exit /b 1
)

endlocal
