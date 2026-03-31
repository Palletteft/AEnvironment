package logger

import "go.uber.org/zap"

// Infof logs at INFO level using the global zap SugaredLogger.
func Infof(template string, args ...interface{}) { zap.S().Infof(template, args...) }

// Warnf logs at WARN level using the global zap SugaredLogger.
func Warnf(template string, args ...interface{}) { zap.S().Warnf(template, args...) }

// Debugf logs at DEBUG level using the global zap SugaredLogger.
func Debugf(template string, args ...interface{}) { zap.S().Debugf(template, args...) }

// Errorf logs at ERROR level using the global zap SugaredLogger.
func Errorf(template string, args ...interface{}) { zap.S().Errorf(template, args...) }

// Fatalf logs at FATAL level then calls os.Exit(1).
func Fatalf(template string, args ...interface{}) { zap.S().Fatalf(template, args...) }

// Fatal logs at FATAL level then calls os.Exit(1).
func Fatal(args ...interface{}) { zap.S().Fatal(args...) }

// Printf is an alias for Infof, for compatibility with the standard library log package.
func Printf(template string, args ...interface{}) { zap.S().Infof(template, args...) }

// Println logs at INFO level, for compatibility with the standard library log package.
func Println(args ...interface{}) { zap.S().Info(args...) }
