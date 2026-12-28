package document

import "golang.org/x/sys/windows"

func publishNew(stage, destination string) error {
	from, err := windows.UTF16PtrFromString(stage)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	// MoveFile (unlike MoveFileEx with REPLACE_EXISTING) refuses an existing name.
	return windows.MoveFile(from, to)
}
