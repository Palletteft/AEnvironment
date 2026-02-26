package errcode

import (
	"fmt"

	"github.com/go-resty/resty/v2"
)

var (
	Success = New(20000, "Success")

	// 400
	InvalidParam         = New(40000, "Invalid Parameters")
	InvalidUriError      = New(40001, "Invalid URI")
	InvalidFile          = New(40002, "Invalid file")
	InvalidProvider      = New(40011, "Invalid Provider")
	InvalidBatchEndPoint = New(40012, "Invalid Batch Endpoint")

	// 401
	Unauthorized       = New(40100, "Invalid API key")
	APIKeyNotFound     = New(40101, "API key not found")
	AuthorizationError = New(40102, "Authorization error")

	// 402
	NotEnoughBalance = New(40200, "Project balance not enough") // 402 or 403?

	// 403
	Forbidden = New(40300, "No authorization to access")

	// 404
	InvalidEndpoint   = New(40401, "Invalid endpoint")
	ProjectNotFound   = New(40402, "Project not found")
	ModelNotSupported = New(40403, "Model not supported by this endpoint")
	ResourceNotFound  = New(40404, "Resource not found")
	BudgetNotFound    = New(40405, "Budget not found")
	TeamNotFound      = New(40408, "Team not found")

	// 405
	InvalidMethod = New(40501, "Method not allowed on this endpoint")

	// 422
	UnprocessableEntity = New(42200, "Unprocessable entity Parameters error")
	BadBatchModel       = New(42201, "Batch requests must use the same model")
	BadBatchURL         = New(42202, "Batch requests must match the endpoint in the request body ")

	// 429
	RateLimitExceeded = New(42900, "Rate limit exceeded")

	// 451
	UnavailableForLegalReasons = New(45100, "Unavailable for legal reasons")

	// 5xx
	InternalError   = New(50000, "Internal Server Error")
	MySQLError      = New(50001, "MySQL Error")
	ConversionError = New(50002, "Internal Data Conversion Error")
)

func HttpCodeToErrCode(httpCode int) int32 {
	return int32(httpCode * 100)
}

type Errors struct {
	Retcode int32  `json:"retcode"`
	Message string `json:"message"`
}

func (e *Errors) Error() string {
	return e.Message
}

func New(code int32, message string) *Errors {
	return &Errors{
		Retcode: code,
		Message: message,
	}
}

func NewFromError(err error) *Errors {
	if err == nil {
		return InternalError
	}
	if e, ok := err.(*Errors); ok {
		return e
	}
	return InternalError.WithMessage(err.Error())
}

func NewFromRestyResponse(resp *resty.Response) *Errors {
	return &Errors{
		Retcode: int32(resp.StatusCode()) * 100,
		Message: resp.String(),
	}
}

func (e *Errors) WithMessage(msg string) *Errors {
	return &Errors{
		Retcode: e.Retcode,
		Message: msg,
	}
}

func (e *Errors) WithMessagef(format string, a ...interface{}) *Errors {
	return &Errors{
		Retcode: e.Retcode,
		Message: fmt.Sprintf(format, a...),
	}
}

func (e *Errors) GetHTTPStatus() int {
	return int(e.Retcode) / 100
}
