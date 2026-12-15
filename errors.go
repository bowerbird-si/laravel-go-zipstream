package zipstream

import "errors"

var (
	// ErrInvalidConfig reports invalid archive, entry, or remote options.
	ErrInvalidConfig = errors.New("invalid configuration")
	// ErrInvalidFileName reports an unsafe or unrepresentable ZIP entry name.
	ErrInvalidFileName = errors.New("invalid ZIP entry name")
	// ErrArchiveFinished reports an operation on a finished or failed archive.
	ErrArchiveFinished = errors.New("archive finished")
	// ErrSimulationNotFinished reports replay before ZipStream\ZipStream::finish.
	ErrSimulationNotFinished = errors.New("simulation not finished")
	// ErrSimulationFileUnknown corresponds to ZipStream\Exception\SimulationFileUnknownException.
	ErrSimulationFileUnknown = errors.New("simulation requires a known or replayable source")
	// ErrFileNotFound corresponds to ZipStream\Exception\FileNotFoundException.
	ErrFileNotFound = errors.New("file not found")
	// ErrFileNotReadable corresponds to ZipStream\Exception\FileNotReadableException.
	ErrFileNotReadable = errors.New("file not readable")
	// ErrFileSizeIncorrect corresponds to ZipStream\Exception\FileSizeIncorrectException.
	ErrFileSizeIncorrect = errors.New("file size incorrect")
	// ErrStreamNotSeekable corresponds to ZipStream\Exception\StreamNotSeekableException.
	ErrStreamNotSeekable = errors.New("stream not seekable")
	// ErrOverflow corresponds to ZipStream\Exception\OverflowException.
	ErrOverflow = errors.New("ZIP format limit exceeded")
	// ErrDOSTimeOverflow corresponds to ZipStream\Exception\DosTimeOverflowException.
	ErrDOSTimeOverflow = errors.New("timestamp outside DOS range")
	// ErrLimitExceeded reports a configured resource limit.
	ErrLimitExceeded = errors.New("resource limit exceeded")
	// ErrRemoteDisabled reports a disabled remote source.
	ErrRemoteDisabled = errors.New("remote URLs disabled")
	// ErrRemoteBlocked reports a remote target outside the configured network policy.
	ErrRemoteBlocked = errors.New("remote target blocked")
	// ErrRemoteFailed reports a remote transport or HTTP response failure.
	ErrRemoteFailed = errors.New("remote request failed")
	// ErrPathNotAllowed reports a path outside the allowed local roots.
	ErrPathNotAllowed = errors.New("path outside allowed roots")
	// ErrNotWritable reports a failed output operation.
	ErrNotWritable = errors.New("output not writable")
)

// Error describes a failed operation. Use errors.Is to match Kind or the underlying Err.
type Error struct {
	// Kind is the category of failure.
	Kind error
	// Op is the operation that failed.
	Op string
	// Message adds context to the failure.
	Message string
	// Err is the optional underlying error.
	Err error
}

// Error returns the operation, category, and available context.
func (e *Error) Error() string {
	message := e.Op
	for _, part := range []string{errorText(e.Kind), e.Message, errorText(e.Err)} {
		if part != "" {
			if message != "" {
				message += ": "
			}
			message += part
		}
	}
	return message
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Is matches the failure category.
func (e *Error) Is(target error) bool { return errors.Is(e.Kind, target) }

// Unwrap returns the underlying error.
func (e *Error) Unwrap() error { return e.Err }

func failure(op string, kind error, message string, cause error) error {
	return &Error{Op: op, Kind: kind, Message: message, Err: cause}
}
