package stacksecrets

import "errors"

var (
	ErrDenied  = errors.New(SecretDenied.Message())
	ErrMissing = errors.New(SecretMissing.Message())
)

// The init volume survives restarts. A fresh attempt ID distinguishes a
// completed start from a result left by a previous process.
const ResultFile = "result.json"

type InitResult struct {
	Attempt string
	Status  InitStatus
}

type InitStatus string

const (
	InitReady         InitStatus = "ready"
	InvalidBootstrap  InitStatus = "bootstrap"
	SecretDenied      InitStatus = "denied"
	SecretMissing     InitStatus = "missing"
	ResolutionFailed  InitStatus = "resolution"
	InvalidValues     InitStatus = "values"
	EnvironmentFailed InitStatus = "environment"
	FileFailed        InitStatus = "file"
	EntrypointMissing InitStatus = "entrypoint"
	ExecFailed        InitStatus = "exec"
	ReportFailed      InitStatus = "report"
)

// Message deliberately never interpolates container-controlled data.
func (s InitStatus) Message() string {
	switch s {
	case InvalidBootstrap:
		return "invalid secret init configuration"
	case SecretDenied:
		return "secret access denied. Check the stack grant and provider credentials"
	case SecretMissing:
		return "secret not found. Check the provider path, key and version"
	case ResolutionFailed:
		return "secret resolution failed. Check resolver connectivity, TLS and provider availability"
	case InvalidValues:
		return "incomplete secret response"
	case EnvironmentFailed:
		return "cannot set a secret environment variable"
	case FileFailed:
		return "cannot write a secret file under /run/secrets"
	case EntrypointMissing:
		return "application entrypoint not found"
	case ExecFailed:
		return "cannot execute application entrypoint"
	case ReportFailed:
		return "cannot report secret initialization status"
	default:
		return "invalid secret initialization result"
	}
}
