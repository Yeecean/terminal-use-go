//go:build windows

package sshwin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	accessAllowedAceType = 0
	accessDeniedAceType  = 1
	genericReadBit       = 0x80000000
	genericAllBit        = 0x10000000
)

// CheckPrivateFile validates that path refers to a regular non-reparse disk
// file owned by the current user whose DACL grants access only to the current
// user, NT AUTHORITY\SYSTEM, and BUILTIN\Administrators.
func CheckPrivateFile(path string) error {
	h, err := openVerifiedPrivateFile(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return err
	}
	return windows.CloseHandle(h)
}

// ReadPrivateFile validates path and reads its bytes from the same verified
// file handle to prevent path-swap TOCTOU races.
func ReadPrivateFile(path string) ([]byte, error) {
	h, err := openVerifiedPrivateFile(path, windows.GENERIC_READ|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read private file: %w", err)
	}
	return data, nil
}

func openVerifiedPrivateFile(path string, desiredAccess uint32) (windows.Handle, error) {
	if err := checkNoReparseChain(path); err != nil {
		return windows.InvalidHandle, err
	}
	utf16Path, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return windows.InvalidHandle, fmt.Errorf("private file path: %w", err)
	}
	h, err := windows.CreateFile(
		utf16Path,
		desiredAccess,
		windows.FILE_SHARE_READ,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return windows.InvalidHandle, fmt.Errorf("private file: %w", err)
	}
	if err := verifyPrivateHandle(h); err != nil {
		_ = windows.CloseHandle(h)
		return windows.InvalidHandle, err
	}
	return h, nil
}

func checkNoReparseChain(path string) error {
	current := path
	for {
		utf16Path, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return fmt.Errorf("private file path: %w", err)
		}
		attrs, err := windows.GetFileAttributes(utf16Path)
		if err != nil {
			return fmt.Errorf("private file: %w", err)
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			if current == path {
				return errors.New("private file must not be a symlink or reparse point")
			}
			return errors.New("private file parent must not be a symlink or reparse point")
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func verifyPrivateHandle(h windows.Handle) error {
	fileType, err := windows.GetFileType(h)
	if err != nil {
		return fmt.Errorf("private file type: %w", err)
	}
	if fileType != windows.FILE_TYPE_DISK {
		return errors.New("private file must be a regular disk file")
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fmt.Errorf("private file info: %w", err)
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 {
		return errors.New("private file must be a regular file and not a reparse point")
	}

	sd, err := windows.GetSecurityInfo(
		h,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION,
	)
	if err != nil {
		return fmt.Errorf("private file security info: %w", err)
	}
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("get current user SID: %w", err)
	}
	currentSID := tokenUser.User.Sid
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return fmt.Errorf("create SYSTEM SID: %w", err)
	}
	adminsSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("create Administrators SID: %w", err)
	}

	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("private file owner: %w", err)
	}
	if owner == nil || !owner.Equals(currentSID) {
		return errors.New("private file must be owned by the current user")
	}

	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("private file DACL: %w", err)
	}
	if dacl == nil {
		return errors.New("private file has no DACL")
	}

	currentAllowed := false
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("private file ACE %d: %w", i, err)
		}
		if ace == nil {
			return fmt.Errorf("private file ACE %d is nil", i)
		}
		switch ace.Header.AceType {
		case accessAllowedAceType:
			if ace.Header.AceSize < 8 {
				return errors.New("private file contains malformed ACE")
			}
			mask := uint32(ace.Mask)
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !sid.IsValid() {
				return errors.New("private file contains invalid SID in ACE")
			}
			if mask == 0 {
				continue
			}
			if !sid.Equals(currentSID) && !sid.Equals(systemSID) && !sid.Equals(adminsSID) {
				return errors.New("private file is accessible by untrusted accounts")
			}
			if sid.Equals(currentSID) && mask&(windows.FILE_READ_DATA|genericReadBit|genericAllBit) != 0 {
				currentAllowed = true
			}
		case accessDeniedAceType:
			// Explicit deny entries only restrict access.
		default:
			return errors.New("private file contains unsupported ACE type")
		}
	}
	if !currentAllowed {
		return errors.New("private file does not grant read access to the current user")
	}
	return nil
}
