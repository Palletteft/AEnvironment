/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package middleware

import (
	"bytes"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Logger is the global zap logger instance, initialized by InitLogger.
var Logger *zap.SugaredLogger

var bufPool = buffer.NewPool()

// pipeEncoder wraps a zapcore.Encoder to produce pipe-separated log lines:
// timestamp|LEVEL|caller|message[|json_fields]
type pipeEncoder struct {
	zapcore.Encoder
}

func (e *pipeEncoder) Clone() zapcore.Encoder {
	return &pipeEncoder{e.Encoder.Clone()}
}

func (e *pipeEncoder) EncodeEntry(entry zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	buf := bufPool.Get()
	buf.AppendString(entry.Time.Format("2006-01-02T15:04:05.000Z07:00"))
	buf.AppendByte('|')
	buf.AppendString(entry.Level.CapitalString())
	buf.AppendByte('|')
	if entry.Caller.Defined {
		buf.AppendString(entry.Caller.TrimmedPath())
	}
	buf.AppendByte('|')
	buf.AppendString(entry.Message)
	if len(fields) > 0 {
		inner, err := e.Encoder.EncodeEntry(zapcore.Entry{}, fields)
		if err == nil {
			buf.AppendByte('|')
			buf.AppendString(inner.String())
			inner.Free()
		}
	}
	buf.AppendByte('\n')
	return buf, nil
}

// InitLogger initializes zap logger with log rotation
func InitLogger(logPath string) *zap.Logger {
	if logPath == "" {
		logPath = "./log/api-service.log"
	}

	logDir := filepath.Dir(logPath)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		logPath = "./api-service.log"
	}

	encoderCfg := zapcore.EncoderConfig{
		MessageKey:     "msg",
		LevelKey:       "level",
		TimeKey:        "time",
		CallerKey:      "caller",
		EncodeLevel:    zapcore.CapitalLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.StringDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}
	encoder := &pipeEncoder{zapcore.NewJSONEncoder(encoderCfg)}

	logWriter := zapcore.AddSync(&lumberjack.Logger{
		Filename:   logPath,
		MaxSize:    100,
		MaxBackups: 30,
		MaxAge:     0,
		Compress:   false,
	})
	consoleDebugging := zapcore.Lock(os.Stdout)
	core := zapcore.NewTee(
		zapcore.NewCore(encoder, consoleDebugging, zapcore.DebugLevel),
		zapcore.NewCore(encoder.Clone(), logWriter, zapcore.DebugLevel),
	)
	l := zap.New(core, zap.AddCaller())
	Logger = l.Sugar()
	zap.ReplaceGlobals(l)
	// Redirect the standard library log to our zap logger.
	log.SetFlags(0)
	log.SetOutput(&zapStdWriter{l.WithOptions(zap.AddCallerSkip(3))})
	return l
}

// zapStdWriter redirects standard log output into the zap logger.
type zapStdWriter struct{ l *zap.Logger }

func (w *zapStdWriter) Write(p []byte) (int, error) {
	msg := string(bytes.TrimRight(p, "\n"))
	w.l.Info(msg)
	return len(p), nil
}

// ResponseWriter is a custom ResponseWriter for capturing response body
type ResponseWriter struct {
	gin.ResponseWriter
	body *bytes.Buffer
}

// Write overrides Write method to capture response body
func (w ResponseWriter) Write(b []byte) (int, error) {
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}

// WriteString overrides WriteString method to capture response body
func (w ResponseWriter) WriteString(s string) (int, error) {
	w.body.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}

// LoggingMiddleware creates logging middleware
func LoggingMiddleware(logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {

		// Filter health check path, don't log
		if c.Request.URL.Path == "/health" {
			c.Next()
			return
		}

		start := time.Now()

		// Read request body
		var reqBody []byte
		if c.Request.Body != nil {
			reqBody, _ = io.ReadAll(c.Request.Body)
			// Restore Body, because ReadAll consumes it
			c.Request.Body = io.NopCloser(bytes.NewBuffer(reqBody))
		}

		// Create custom ResponseWriter to capture response
		blw := &ResponseWriter{
			ResponseWriter: c.Writer,
			body:           bytes.NewBufferString(""),
		}
		c.Writer = blw

		// Continue processing request
		c.Next()

		// Calculate processing time
		latency := time.Since(start)

		// Get response status code
		statusCode := c.Writer.Status()

		// log redirect forward pod name and ip
		allHeaders := make(map[string]string)
		for name, values := range c.Request.Header {
			if len(values) > 0 {
				allHeaders[name] = values[0]
			}
		}
		// Log
		fields := []zap.Field{
			zap.String("method", c.Request.Method),
			zap.String("path", c.Request.URL.Path),
			zap.Any("headers", allHeaders),
			zap.Int("status", statusCode),
			zap.Duration("latency", latency),
			zap.String("client_ip", c.ClientIP()),
		}

		// Add request body (if exists)
		if len(reqBody) > 0 {
			fields = append(fields, zap.String("request_body", string(reqBody)))
		}

		// Add response body (if exists)
		respBody := blw.body.String()
		if len(respBody) > 0 {
			const maxRespLen = 2000
			if len(respBody) > maxRespLen {
				respBody = respBody[:maxRespLen] + "...(truncated)"
			}
			fields = append(fields, zap.String("response_body", respBody))
		}

		// Log error information (if any)
		if len(c.Errors) > 0 {
			fields = append(fields, zap.String("error", c.Errors.ByType(gin.ErrorTypePrivate).String()))
		}

		// Determine log level based on status code
		if statusCode >= 500 {
			logger.Error("API Error", fields...)
		} else if statusCode >= 400 {
			logger.Warn("API Warning", fields...)
		} else {
			logger.Info("API Access", fields...)
		}
	}
}
