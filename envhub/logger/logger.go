package log

import (
	"context"
	"envhub/constant"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

var Logger Log

type LoggerImpl struct {
	level        string
	printCtxKeys []string
	fields       Fields
	requestID    string
	loggerName   string
	debugWriter  *os.File
	infoWriter   *os.File
	warnWriter   *os.File
	errorWriter  *os.File
	fatalWriter  *os.File
	accessWriter *os.File
	dataWriter   *os.File
	mu           sync.Mutex
}

func InitLogger(printCtxKeys []string) {
	Logger = &LoggerImpl{
		level:        constant.LogLevelInfo,
		printCtxKeys: printCtxKeys,
		fields:       make(Fields),
	}

	log.SetFlags(0)
}

func InitLoggerWithFile(logFilePath string) error {
	level := constant.LogLevelInfo
	logDir := filepath.Dir(logFilePath)
	if err := os.MkdirAll(logDir, 0755); err != nil {
		return err
	}

	debugFile, err := os.OpenFile(filepath.Join(logDir, "debug.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	infoFile, err := os.OpenFile(filepath.Join(logDir, "info.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	warnFile, err := os.OpenFile(filepath.Join(logDir, "warn.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	errorFile, err := os.OpenFile(filepath.Join(logDir, "error.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	fatalFile, err := os.OpenFile(filepath.Join(logDir, "fatal.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	accessFile, err := os.OpenFile(filepath.Join(logDir, "access.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	dataFile, err := os.OpenFile(filepath.Join(logDir, "data.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return err
	}

	Logger = &LoggerImpl{
		level:        level,
		printCtxKeys: []string{},
		fields:       make(Fields),
		debugWriter:  debugFile,
		infoWriter:   infoFile,
		warnWriter:   warnFile,
		errorWriter:  errorFile,
		fatalWriter:  fatalFile,
		accessWriter: accessFile,
		dataWriter:   dataFile,
	}

	log.SetFlags(0)

	return nil
}

func (l *LoggerImpl) Debug(msg string) {
	l.log("DEBUG", msg)
}

func (l *LoggerImpl) Debugf(format string, a ...interface{}) {
	l.log("DEBUG", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) Info(msg string) {
	l.log("INFO", msg)
}

func (l *LoggerImpl) Infof(format string, a ...interface{}) {
	l.log("INFO", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) Warn(msg string) {
	l.log("WARN", msg)
}

func (l *LoggerImpl) Warnf(format string, a ...interface{}) {
	l.log("WARN", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) Error(msg string) {
	l.log("ERROR", msg)
}

func (l *LoggerImpl) Errorf(format string, a ...interface{}) {
	l.log("ERROR", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) Fatal(msg string) {
	l.log("FATAL", msg)
	os.Exit(1)
}

func (l *LoggerImpl) Fatalf(format string, a ...interface{}) {
	l.log("FATAL", fmt.Sprintf(format, a...))
	os.Exit(1)
}

func (l *LoggerImpl) Access(msg string) {
	l.log("ACCESS", msg)
}

func (l *LoggerImpl) Accessf(format string, a ...interface{}) {
	l.log("ACCESS", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) Data(msg string) {
	l.log("DATA", msg)
}

func (l *LoggerImpl) Dataf(format string, a ...interface{}) {
	l.log("DATA", fmt.Sprintf(format, a...))
}

func (l *LoggerImpl) WithField(key string, value interface{}) Log {
	newLogger := l.copy()
	newLogger.fields[key] = value
	return newLogger
}

func (l *LoggerImpl) WithFields(fields Fields) Log {
	newLogger := l.copy()
	for k, v := range fields {
		newLogger.fields[k] = v
	}
	return newLogger
}

func (l *LoggerImpl) WithRequestId(id string) Log {
	newLogger := l.copy()
	newLogger.requestID = id
	return newLogger
}

func (l *LoggerImpl) WithCtxKeys(ctx context.Context) Log {
	if len(l.printCtxKeys) == 0 {
		return l
	}

	var kvs []string
	for _, k := range l.printCtxKeys {
		v := ctx.Value(k)
		if v == nil {
			kvs = append(kvs, fmt.Sprintf("%s:-", k))
		} else {
			kvs = append(kvs, fmt.Sprintf("%s:%v", k, v))
		}
	}

	newLogger := l.copy()
	newLogger.loggerName = strings.Join(kvs, ";")
	return newLogger
}

func (l *LoggerImpl) Close() error {
	var errs []error

	if l.debugWriter != nil {
		if err := l.debugWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.infoWriter != nil {
		if err := l.infoWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.warnWriter != nil {
		if err := l.warnWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.errorWriter != nil {
		if err := l.errorWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.fatalWriter != nil {
		if err := l.fatalWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.accessWriter != nil {
		if err := l.accessWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if l.dataWriter != nil {
		if err := l.dataWriter.Close(); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("close logger file err: %v", errs)
	}

	return nil
}

func (l *LoggerImpl) copy() *LoggerImpl {
	newLogger := &LoggerImpl{
		level:        l.level,
		printCtxKeys: make([]string, len(l.printCtxKeys)),
		fields:       make(Fields),
		requestID:    l.requestID,
		loggerName:   l.loggerName,
		debugWriter:  l.debugWriter,
		infoWriter:   l.infoWriter,
		warnWriter:   l.warnWriter,
		errorWriter:  l.errorWriter,
		fatalWriter:  l.fatalWriter,
		accessWriter: l.accessWriter,
		dataWriter:   l.dataWriter,
	}

	copy(newLogger.printCtxKeys, l.printCtxKeys)
	for k, v := range l.fields {
		newLogger.fields[k] = v
	}

	return newLogger
}

func (l *LoggerImpl) log(level, msg string) {
	// Time|Level|request_id|Msg
	timestamp := time.Now().Format("2006-01-02T15:04:05.000Z07:00")

	var parts []string
	parts = append(parts, timestamp)

	// 获取文件路径和行号，到根目录 llm-gateway，按照当前的logger封装深度为3
	_, filePath, line, ok := runtime.Caller(2)
	if !ok {
		filePath = "???"
		line = 0
	}
	trimmedFilepath := trimPath(filePath, "llm-gateway")
	fileInfo := fmt.Sprintf("%s:%d", trimmedFilepath, line)

	parts = append(parts, level)
	parts = append(parts, fileInfo)

	if l.requestID != "" {
		parts = append(parts, l.requestID)
	} else {
		parts = append(parts, "-")
	}

	parts = append(parts, msg)

	if len(l.fields) > 0 {
		var fieldStrs []string
		for k, v := range l.fields {
			fieldStrs = append(fieldStrs, fmt.Sprintf("%s=%v", k, v))
		}
		parts = append(parts, strings.Join(fieldStrs, " "))
	}

	logLine := strings.Join(parts, "|")

	// 输出到标准输出
	log.Println(logLine)

	// 按级别写入不同的文件
	l.mu.Lock()
	defer l.mu.Unlock()

	// 根据日志级别写入对应的文件
	var targetWriter *os.File
	switch level {
	case "DEBUG":
		targetWriter = l.debugWriter
	case "INFO":
		targetWriter = l.infoWriter
	case "WARN":
		targetWriter = l.warnWriter
	case "ERROR":
		targetWriter = l.errorWriter
	case "FATAL":
		targetWriter = l.fatalWriter
	case "ACCESS":
		targetWriter = l.accessWriter
	case "DATA":
		targetWriter = l.dataWriter
	}

	if targetWriter != nil {
		_, err := targetWriter.WriteString(logLine + "\n")
		if err != nil {
			log.Printf("写入%s日志文件失败: %v", level, err)
		}
	}
}

// 从绝对路径中裁剪出相对路径
func trimPath(fullPath string, marker string) string {
	idx := strings.Index(fullPath, marker)
	if idx == -1 {
		return filepath.Base(fullPath)
	}
	return fullPath[idx:]
}
