package engine

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Execution helpers run with the interactive user's privileges, never elevated.
// Windows ignores Unix permission bits, so protect its capability with a DACL.
func secureDirectory(directory string) error {
	token := windows.GetCurrentProcessToken()
	if token.IsElevated() {
		return errors.New("YouRun must not run as administrator")
	}
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	userACE := "(A;OICI;FA;;;" + user.User.Sid.String() + ")"
	const systemACE = "(A;OICI;FA;;;SY)"
	// Setting an inheritable DACL propagates it to the entire journal. Check
	// the actual descriptor on every open, accepting only our two explicit
	// grants with inheritance protected. Windows can also set the AI flag.
	current, err := windows.GetNamedSecurityInfo(directory, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err == nil {
		switch current.String() {
		case "D:P" + userACE + systemACE, "D:P" + systemACE + userACE,
			"D:PAI" + userACE + systemACE, "D:PAI" + systemACE + userACE:
			return nil
		}
	}
	sd, err := windows.SecurityDescriptorFromString("D:P" + userACE + systemACE)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(directory, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
