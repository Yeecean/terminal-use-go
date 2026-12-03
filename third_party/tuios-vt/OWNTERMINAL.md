# OwnTerminal local VT patch

This is the complete Go module `tuios.dev/vt` v0.3.3, copied from module
commit `ecee8719f9951cf95fb4cc3333c5376eee88148c`; its module sum is
`h1:vGUx4zCKDaeF/O3DUNGgn+7uI/pydF8Dtm/PRvj19/A=`. The original LICENSE and
NOTICE remain in this directory.

The only change to upstream files is in `cc.go`: an explicit LF, VT or FF
clears the current row's old soft-wrap flag before moving down. This matches
xterm's handling of Windows console redraws. True automatic wraps continue
through the existing `index` path. Remove this fork and the root `go.mod`
replacement after a tested upstream release fixes the behavior. The regression
is `internal/terminal/read_windows_test.go:TestReadClearsWrapOnExplicitLineFeed`.
