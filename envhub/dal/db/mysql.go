package db

import (
	"context"
	"envhub/config"
	"envhub/errcode"
	"envhub/tracing"
	"fmt"
	"log"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	logs "envhub/logger"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	dblogger "gorm.io/gorm/logger"
)

const (
	gormSpanStartTimeKey = "gorm-tracing:span"
)

var (
	goSrcRegexp        = regexp.MustCompile(`gorm\.io/gorm(@.*)?/.*\.go`)
	goTestRegexp       = regexp.MustCompile(`gorm\.io/gorm(@.*)?/.*test\.go`)
	receiverNormRegexp = regexp.MustCompile("\\*|\\(|\\)")
)

type MySQLClient struct {
	writeDB *gorm.DB
	readDB  *gorm.DB
}

var Client = &MySQLClient{}

func (c *MySQLClient) GetWriteDB(ctx context.Context) *gorm.DB {
	return c.writeDB.WithContext(ctx).Scopes(tracing.GormV2InjectTraceRequestID(ctx))
}

func (c *MySQLClient) GetReadDB(ctx context.Context) *gorm.DB {
	return c.readDB.WithContext(ctx).Scopes(tracing.GormV2InjectTraceRequestID(ctx))
}

func register(db *gorm.DB) *gorm.DB {
	afterFunc := func() func(*gorm.DB) {
		return func(scope *gorm.DB) {
			after(scope)
		}
	}

	db.Callback().Create().Before("gorm:before_create").Register("gorm_tracing:before_create", before)
	db.Callback().Create().After("gorm:after_create").Register("gorm_tracing:after_create", afterFunc())
	db.Callback().Update().Before("gorm:before_update").Register("gorm_tracing:before_update", before)
	db.Callback().Update().After("gorm:after_update").Register("gorm_tracing:after_update", afterFunc())
	db.Callback().Delete().Before("gorm:before_delete").Register("gorm_tracing:before_delete", before)
	db.Callback().Delete().After("gorm:after_delete").Register("gorm_tracing:after_delete", afterFunc())
	db.Callback().Query().Before("gorm:query").Register("gorm_tracing:before_query", before)
	db.Callback().Query().After("gorm:after_query").Register("gorm_tracing:after_query", afterFunc())
	db.Callback().Row().Before("gorm:row_query").Register("gorm_tracing:before_row_query", before)
	db.Callback().Row().After("gorm:row_query").Register("gorm_tracing:after_row_query", afterFunc())

	return db
}

func before(scope *gorm.DB) {
	tracing.GormV2StartSpan(scope, funcName())

	scope.Set(gormSpanStartTimeKey, time.Now())
}

func after(scope *gorm.DB) {
	tracing.GormV2ReportSpan(scope)
}

func funcName() string {
	for i := 3; i < 15; i++ {
		pc, file, _, ok := runtime.Caller(i)
		if ok && (!goSrcRegexp.MatchString(file) || goTestRegexp.MatchString(file)) {
			funcFullname := runtime.FuncForPC(pc).Name()
			ss := strings.Split(funcFullname, ".")
			length := len(ss)
			receiver := receiverNormRegexp.ReplaceAllString(ss[length-2], "")
			funcName := strings.Join([]string{receiver, ss[length-1]}, ".")
			return funcName
		}
	}
	return ""
}

// Init initializes MySQL from config center (config.AppCf.DBConfig)
func Init() error {
	if config.AppCf == nil || config.AppCf.DBConfig == nil {
		return fmt.Errorf("DBConfig is nil, use InitFromConfig for env-based init")
	}
	return InitFromConfig(config.AppCf.DBConfig)
}

// InitFromConfig initializes MySQL from given config. Used for integration tests with env vars.
// When SlaveHost is empty, uses Host for both read and write (single-node).
func InitFromConfig(cfg *config.DatabaseConfig) error {
	if cfg == nil {
		return fmt.Errorf("DatabaseConfig is nil")
	}
	slaveHost := cfg.SlaveHost
	slavePort := cfg.SlavePort
	if slaveHost == "" {
		slaveHost = cfg.Host
	}
	if slavePort == 0 {
		slavePort = cfg.Port
	}

	var err error
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%v)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		cfg.Username, cfg.Password, cfg.Host, cfg.Port, cfg.Database)
	writeDB, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
		Logger: dblogger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), dblogger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  dblogger.Warn,
			IgnoreRecordNotFoundError: false,
			Colorful:                  true,
			ParameterizedQueries:      false,
		}),
	})
	if err != nil {
		logs.Errorf("failed to connect master database: %v", err)
		return err
	}
	writeSqlDB, err := writeDB.DB()
	if err != nil {
		logs.Errorf("failed to get sql.DB from master gorm DB: %v", err)
		return err
	}
	if err := writeSqlDB.Ping(); err != nil {
		logs.Errorf("failed to ping master database: %v", err) // 明确是Ping失败
		return err
	}
	writeSqlDB.SetConnMaxLifetime(30 * time.Minute)
	writeSqlDB.SetMaxIdleConns(10)
	writeSqlDB.SetMaxOpenConns(50)
	writeDB = register(writeDB)
	Client.writeDB = writeDB

	slaveDsn := fmt.Sprintf("%s:%s@tcp(%s:%v)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		cfg.Username, cfg.Password, slaveHost, slavePort, cfg.Database)
	readDB, err := gorm.Open(mysql.Open(slaveDsn), &gorm.Config{
		Logger: dblogger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), dblogger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  dblogger.Warn,
			IgnoreRecordNotFoundError: false,
			Colorful:                  true,
			ParameterizedQueries:      false,
		}),
	})
	if err != nil {
		logs.Errorf("failed to connect slave database: %v", err)
		return err
	}
	readSqlDB, err := readDB.DB()
	if err != nil {
		logs.Errorf("failed to get sql.DB from slave gorm DB: %v", err)
		return err
	}
	if err = readSqlDB.Ping(); err != nil {
		logs.Errorf("failed to ping slave database: %v", err)
		return err
	}
	readSqlDB.SetConnMaxLifetime(30 * time.Minute)
	readSqlDB.SetMaxIdleConns(20)
	readSqlDB.SetMaxOpenConns(100)
	readDB = register(readDB)
	Client.readDB = readDB

	return nil
}

func WithTransaction(ctx context.Context, fn func(tx *gorm.DB) error) (err error) {
	start := time.Now()
	defer func() {
		duration := time.Since(start)
		logs.WithCtx(ctx).Debugf("[WithTransaction] transaction done | duration=%s | err=%v", duration, err)
	}()

	return Client.GetWriteDB(ctx).Transaction(func(tx *gorm.DB) (err error) {
		defer func() {
			if r := recover(); r != nil {
				logs.CtxError(ctx, "[WithTransaction] panic occurred: %v\n%s", r, debug.Stack())
				err = errcode.MySQLError.WithMessagef("transaction failed due to panic: %s", r)
			}
		}()

		err = fn(tx)
		return err
	})
}
