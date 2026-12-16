package handler

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"yingce/backend/internal/service"
)

func registerArkPricingRoutes(r *gin.RouterGroup, svc *service.Service) {
	const path = "/admin/ark-pricing"
	r.GET(path, func(c *gin.Context) {
		actor, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		view, err := svc.AdminArkPricing(actor)
		if err != nil {
			failService(c, err)
			return
		}
		c.Header("Cache-Control", "no-store")
		ok(c, view)
	})
	r.PUT(path, func(c *gin.Context) {
		actor, err := currentUser(c, svc)
		if err != nil {
			failService(c, err)
			return
		}
		if err := svc.RequireAdmin(actor); err != nil {
			failService(c, err)
			return
		}
		var req struct {
			Enabled       *bool   `json:"enabled"`
			YuanPerCredit float64 `json:"yuanPerCredit"`
			Multiplier    float64 `json:"multiplier"`
			Revision      *int64  `json:"revision"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
		dec.DisallowUnknownFields()
		if c.ContentType() != "application/json" || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF || req.Enabled == nil || req.Revision == nil {
			failService(c, service.BadAuthRequest("请提交完整的火山计费配置及版本号"))
			return
		}
		view, err := svc.UpdateArkPricing(actor, service.ArkPricingInput{Enabled: *req.Enabled, YuanPerCredit: req.YuanPerCredit, Multiplier: req.Multiplier, Revision: *req.Revision})
		if err != nil {
			failService(c, err)
			return
		}
		ok(c, view)
	})
}
