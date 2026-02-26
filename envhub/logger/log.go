package log

import (
	"context"
	"envhub/constant"

	"google.golang.org/grpc/metadata"
)

type Log interface {
	Debug(msg string)
	Debugf(format string, a ...interface{})

	Info(msg string)
	Infof(format string, a ...interface{})

	Warn(msg string)
	Warnf(format string, a ...interface{})

	Error(msg string)
	Errorf(format string, a ...interface{})

	Fatal(msg string)
	Fatalf(format string, a ...interface{})

	Access(msg string)
	Accessf(format string, a ...interface{})

	Data(msg string)
	Dataf(format string, a ...interface{})

	WithField(key string, value interface{}) Log
	WithFields(fields Fields) Log

	WithRequestId(id string) Log

	WithCtxKeys(ctx context.Context) Log

	Close() error
}

type Fields map[string]interface{}

type Option struct {
	DirPath        string
	MaxFileSize    string
	RotateDuration string
	Level          string
	BackCount      uint32
	BackTime       string
	MetaOption     string
	PrintCtxKeys   []string

	// MaxBytesPerLine 表示一行日志的最大字节数，超过这个字节数会被截断。
	MaxBytesPerLine uint32
}

func Debugf(format string, a ...interface{}) {
	Logger.Debugf(format, a...)
}

func Infof(format string, a ...interface{}) {
	Logger.Infof(format, a...)
}

func Error(msg string) {
	Logger.Error(msg)
}

func Errorf(format string, a ...interface{}) {
	Logger.Errorf(format, a...)
}

func CtxInfo(ctx context.Context, format string, a ...interface{}) {
	logger := WithCtx(ctx)
	logger.Infof(format, a...)
}

func CtxError(ctx context.Context, format string, a ...interface{}) {
	logger := WithCtx(ctx)
	logger.Errorf(format, a...)
}

func WithCtx(ctx context.Context) Log {
	logger := Logger.WithCtxKeys(ctx)

	requestId, ok := ctx.Value(constant.HeaderRequestId).(string)
	if ok {
		return logger.WithRequestId(requestId)
	}

	meta, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return logger
	}

	getVal := func(val []string) string {
		if len(val) == 0 {
			return ""
		}
		return val[0]
	}

	return logger.WithRequestId(getVal(meta.Get(constant.HeaderRequestId)))
}
