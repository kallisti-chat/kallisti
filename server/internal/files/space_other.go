//go:build !linux && !darwin

package files

import "errors"

// FreeSpace is not known here: uploads are not checked against it.
func FreeSpace(string) (free, total int64, err error) { return 0, 0, errors.ErrUnsupported }
