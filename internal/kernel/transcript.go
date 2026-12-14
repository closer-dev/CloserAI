package kernel

import "errors"

// ErrTranscriptTooLarge means a complete model input cannot fit the supported bound.
var ErrTranscriptTooLarge = errors.New("transcript too large")
