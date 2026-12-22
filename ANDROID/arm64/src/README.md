# android/arm64 source

This is the phone target. It uses Go's native Android build (`GOOS=android`,
`GOARCH=arm64`) and reuses the Linux PTY/Attach/SSH implementation, with
phone-specific shell and CJK-font defaults from `terminalandroid`.

It runs inside the DSH Ubuntu proot on this phone and in Termux. The binary
uses the Android linker at `/system/bin/linker64`, so that path must be
available; the normal Android and Termux environments provide it.
