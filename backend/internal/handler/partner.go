package handler

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"yingce/backend/internal/model"
	"yingce/backend/internal/service"
)

// 服务端只配置两个密钥的摘要。平台 ID 独立于密钥，密钥轮换不改变账号或幂等键。
func registerPartnerRoutes(api *gin.RouterGroup, svc *service.Service) {
	id := os.Getenv("CANVAS_PARTNER_ID")
	generation, err := hex.DecodeString(os.Getenv("CANVAS_PARTNER_KEY_SHA256"))
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(id) || err != nil || len(generation) != sha256.Size {
		return
	}
	credit, err := hex.DecodeString(os.Getenv("CANVAS_PARTNER_RECHARGE_KEY_SHA256"))
	const path = "/partner/v1/users/:externalId"
	base := api.Group(path, partnerAuth(id, "generation", generation))
	base.PUT("", func(c *gin.Context) {
		user, err := svc.EnsurePartnerUser(id, c.Param("externalId"))
		if err != nil {
			partnerFail(c, err)
			return
		}
		sendPartnerUser(c, user)
	})
	account := base.Group("", resolvePartnerUser(id, svc))
	account.GET("", func(c *gin.Context) { sendPartnerUser(c, c.MustGet("partnerUser").(*model.User)) })
	account.GET("/balance", func(c *gin.Context) {
		data, e := svc.PartnerBalance(partnerUserID(c))
		partnerReply(c, data, e)
	})
	account.GET("/ledger", func(c *gin.Context) {
		limit, le := strconv.Atoi(c.DefaultQuery("limit", "20"))
		offset, oe := strconv.Atoi(c.DefaultQuery("offset", "0"))
		if le != nil || oe != nil {
			partnerFail(c, service.BadAuthRequest("分页参数必须为整数"))
			return
		}
		data, e := svc.PartnerLedger(partnerUserID(c), limit, offset)
		partnerReply(c, data, e)
	})
	registerPartnerTaskRoutes(account, svc)
	registerPartnerMediaRoutes(account, svc)

	// 未单独配置充值密钥或两把密钥相同，关闭充值入口。
	if err != nil || len(credit) != sha256.Size || subtle.ConstantTimeCompare(credit, generation) == 1 {
		return
	}
	orders := api.Group(path+"/recharges", partnerAuth(id, "recharge", credit), resolvePartnerUser(id, svc))
	orders.PUT("/:orderId", func(c *gin.Context) {
		var req struct {
			Amount int64 `json:"amountMicrocredits"`
		}
		if !readPartnerJSON(c, &req) {
			return
		}
		data, e := svc.PartnerRecharge(id, partnerUserID(c), c.Param("orderId"), req.Amount)
		partnerReply(c, data, e)
	})
	orders.GET("/:orderId", func(c *gin.Context) {
		data, e := svc.PartnerRechargeStatus(id, partnerUserID(c), c.Param("orderId"))
		partnerReply(c, data, e)
	})
}

func partnerAuth(id, scope string, digest []byte) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		sum := sha256.Sum256([]byte(token))
		if !ok || len(token) < 32 || len(token) > 256 || len(c.Request.Header.Values("Authorization")) != 1 ||
			subtle.ConstantTimeCompare(sum[:], digest) != 1 {
			c.Header("WWW-Authenticate", "Bearer")
			c.Abort()
			writeFailure(c, 401, 401, "partner_unauthorized", "需要有效的平台服务密钥")
			return
		}
		// Node.js fetch 也发送 Sec-Fetch-Mode。仅拒绝浏览器的站点上下文及会话凭据。
		if c.GetHeader("Cookie") != "" || c.GetHeader("Origin") != "" || c.GetHeader("Sec-Fetch-Site") != "" {
			c.Abort()
			writeFailure(c, 403, 403, "server_only", "仅允许服务端调用")
			return
		}
		limit := 600
		bucket := "read"
		if c.Request.Method != http.MethodGet {
			limit = 60
			bucket = "write"
		}
		if !enforceRateLimit(c, "partner:"+id+":"+scope+":"+bucket, limit, time.Minute) {
			c.Abort()
			return
		}
		c.Next()
	}
}

func resolvePartnerUser(id string, svc *service.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, err := svc.PartnerUser(id, c.Param("externalId"))
		if err != nil {
			c.Abort()
			partnerFail(c, err)
			return
		}
		c.Set("partnerUser", user)
		c.Next()
	}
}
func partnerUserID(c *gin.Context) string { return c.MustGet("partnerUser").(*model.User).ID }
func sendPartnerUser(c *gin.Context, u *model.User) {
	ok(c, gin.H{"externalId": c.Param("externalId"), "status": u.Status, "createdAt": u.CreatedAt})
}

func partnerReply(c *gin.Context, data any, err error) {
	if err != nil {
		partnerFail(c, err)
		return
	}
	ok(c, data)
}

// Only expose the business error contract, never internal diagnostics or model configuration.
func partnerFail(c *gin.Context, err error) {
	var e *service.AppError
	var modelErr *service.ModelError
	if errors.As(err, &modelErr) {
		e = modelErr.AppError
	} else {
		errors.As(err, &e)
	}
	if e != nil && e.Status >= 400 && e.Status < 500 {
		safe := *e
		safe.Details = nil
		writeAppError(c, &safe)
		return
	}
	status := http.StatusInternalServerError
	if e != nil && e.Status >= 500 && validErrorStatus(e.Status) {
		status = e.Status
	}
	failInternal(c, status, err)
}

func readPartnerJSON(c *gin.Context, dst any) bool {
	if c.ContentType() != "application/json" {
		writeFailure(c, 415, 415, "invalid_content_type", "请使用 application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		partnerFail(c, service.BadAuthRequest("请提交一个有效的 JSON 对象并核对参数名和类型"))
		return false
	}
	return true
}

func registerPartnerTaskRoutes(g *gin.RouterGroup, svc *service.Service) {
	g.GET("/models", func(c *gin.Context) {
		data, e := svc.PartnerModels(partnerUserID(c))
		partnerReply(c, data, e)
	})
	g.POST("/quotes", func(c *gin.Context) {
		var req service.PartnerGenerationRequest
		if !readPartnerJSON(c, &req) {
			return
		}
		data, e := svc.PartnerQuote(partnerUserID(c), req)
		partnerReply(c, data, e)
	})
	g.POST("/tasks", func(c *gin.Context) {
		uid := partnerUserID(c)
		policy, ok := loadRuntimePolicy(c, svc)
		if !ok || !enforceRateLimit(c, "tasks:"+uid, policy.Request.TaskCreatePerMinute, time.Minute) {
			return
		}
		var req service.PartnerGenerationRequest
		if !readPartnerJSON(c, &req) {
			return
		}
		if len(c.Request.Header.Values("Idempotency-Key")) != 1 {
			partnerFail(c, service.BadAuthRequest("必须提供唯一的 Idempotency-Key 请求头"))
			return
		}
		data, e := svc.PartnerSubmit(uid, c.GetHeader("Idempotency-Key"), req, TraceID(c), RequestID(c))
		partnerReply(c, data, e)
	})
	task := func(c *gin.Context) {
		data, e := svc.PartnerTask(c.Request.Context(), partnerUserID(c), c.Param("taskId"), c.Request.Method == http.MethodPost)
		partnerReply(c, data, e)
	}
	g.GET("/tasks/:taskId", task)
	g.POST("/tasks/:taskId/cancel", task)
}
