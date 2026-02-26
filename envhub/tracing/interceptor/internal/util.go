package internal

import (
	"bytes"
	"fmt"
	"io/ioutil"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gin-gonic/gin"
	"envhub/tracing/interceptor/internal/spanconstant"
)

const contextKeyRequestBody = "_body"

var (
	PodIP = os.Getenv("POD_IP")
)

// GetPodEnv get pod environment variables by key name
func GetPodEnv(key spanconstant.PodSpanTagKey) string {
	switch key {
	case spanconstant.PodIPKey:
		return PodIP
	default:
		return ""
	}
}

// GetRequestIP gets X-Real-Ip if it exists, otherwise calls c.ClientIP()
func GetRequestIP(c *gin.Context) (ip string) {
	ip = strings.TrimSpace(c.GetHeader("X-Real-Ip"))
	if ip == "" {
		ip = c.ClientIP()
	}
	return
}

// GetRequestBody returns request body
func GetRequestBody(req *http.Request) (body []byte, err error) {
	if req.Body != nil {
		// body, err = io.ReadAll(req.Body)
		body, err = ioutil.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}

		// req.Body = io.NopCloser(bytes.NewBuffer(body))
		req.Body = ioutil.NopCloser(bytes.NewBuffer(body))
	} else {
		body = []byte{}
	}

	return
}

// GinRequestBody returns gin context request body
func GinRequestBody(c *gin.Context) (body []byte, err error) {
	if value, ok := c.Get(contextKeyRequestBody); ok {
		return value.([]byte), nil
	}

	body, err = GetRequestBody(c.Request)

	c.Set(contextKeyRequestBody, body)
	return
}

func CallerFuncName(depth int) string {
	if pc, _, _, ok := runtime.Caller(depth); ok {
		funcName := runtime.FuncForPC(pc).Name()     // main.(*MyStruct).foo
		funcName = filepath.Ext(funcName)            // .foo
		funcName = strings.TrimPrefix(funcName, ".") // foo

		return funcName
	}

	return "unknown caller func name"
}

func CallerName(depth int) string {
	if pc, filename, _, ok := runtime.Caller(depth); ok {
		funcName := runtime.FuncForPC(pc).Name()     // main.(*MyStruct).foo
		funcName = filepath.Ext(funcName)            // .foo
		funcName = strings.TrimPrefix(funcName, ".") // foo
		filename = filepath.Base(filename)

		return fmt.Sprintf("%v:%v ", filename, funcName)
	}

	return "unknown caller name"
}
