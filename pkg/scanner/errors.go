package scanner

import "errors"

// ErrDeviceOpenFailed indicates a matching device was found but could not be
// opened, which usually points to missing permissions (udev rules on Linux).
var ErrDeviceOpenFailed = errors.New("failed to open device")

// ErrSignalUnsupported indicates a scanner that cannot be told to beep.
var ErrSignalUnsupported = errors.New("the scanner's protocol has no signals")
