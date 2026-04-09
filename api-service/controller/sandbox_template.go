package controller

import (
	"errors"

	"api-service/service"
	backendmodels "envhub/models"

	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
	"github.com/gin-gonic/gin"
)

type SandboxTemplateController struct {
	service sandboxTemplateControllerService
}

type sandboxTemplateControllerService interface {
	CreateTemplate(spec service.SandboxTemplateCreateSpec) (*sandboxtemplate.TemplateInfo, error)
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
}

type CreateSandboxTemplateRequest struct {
	Name            string `json:"name" binding:"required"`
	RefImage        string `json:"ref_image" binding:"required"`
	CPU             string `json:"cpu" binding:"required"`
	Memory          string `json:"memory" binding:"required"`
	Port            uint32 `json:"port"`
	HealthCheckPort uint32 `json:"health_check_port"`
	WarmUpReplica   int32  `json:"warm_up_replica"`
	TTLSeconds      int32  `json:"ttl_seconds"`
}

func NewSandboxTemplateController(svc sandboxTemplateControllerService) *SandboxTemplateController {
	return &SandboxTemplateController{service: svc}
}

func (ctrl *SandboxTemplateController) Create(c *gin.Context) {
	var req CreateSandboxTemplateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		backendmodels.JSONErrorWithMessage(c, 400, "Invalid request parameters: "+err.Error())
		return
	}

	info, err := ctrl.service.CreateTemplate(service.SandboxTemplateCreateSpec{
		Name:            req.Name,
		RefImage:        req.RefImage,
		CPU:             req.CPU,
		Memory:          req.Memory,
		Port:            req.Port,
		HealthCheckPort: req.HealthCheckPort,
		WarmUpReplica:   req.WarmUpReplica,
		TTLSeconds:      req.TTLSeconds,
	})
	if err != nil {
		var validationErr *service.SandboxTemplateValidationError
		if errors.As(err, &validationErr) {
			backendmodels.JSONErrorWithMessage(c, 400, validationErr.Error())
			return
		}
		backendmodels.JSONErrorWithMessage(c, 500, err.Error())
		return
	}

	backendmodels.JSONSuccess(c, info)
}

func (ctrl *SandboxTemplateController) Get(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		backendmodels.JSONErrorWithMessage(c, 400, "Missing name parameter")
		return
	}

	info, err := ctrl.service.GetTemplate(name)
	if err != nil {
		var validationErr *service.SandboxTemplateValidationError
		if errors.As(err, &validationErr) {
			backendmodels.JSONErrorWithMessage(c, 400, validationErr.Error())
			return
		}
		if service.IsSandboxTemplateNotFoundError(err) {
			backendmodels.JSONErrorWithMessage(c, 404, err.Error())
			return
		}
		backendmodels.JSONErrorWithMessage(c, 500, err.Error())
		return
	}

	backendmodels.JSONSuccess(c, info)
}
