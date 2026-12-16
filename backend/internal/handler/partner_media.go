package handler

import (
	"net/http"
	"time"

	"yingce/backend/internal/service"

	"github.com/gin-gonic/gin"
)

func registerPartnerMediaRoutes(group *gin.RouterGroup, svc *service.Service) {
	group.POST("/resources", func(c *gin.Context) {
		userID := partnerUserID(c)
		if err := svc.RequireStorageWritable(userID); err != nil {
			partnerFail(c, err)
			return
		}
		policy, available := loadRuntimePolicy(c, svc)
		if !available || !enforceRateLimit(c, "resources-upload:"+userID, policy.Request.ResourceUploadPerMinute, time.Minute) {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, (policy.Resource.ResourceUploadMB<<20)+(1<<20))
		if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
			partnerFail(c, service.BadAuthRequest("请使用 multipart/form-data 上传图片，并检查文件大小"))
			return
		}
		form := c.Request.MultipartForm
		if form == nil || len(form.File) != 1 || len(form.File["file"]) != 1 || len(form.Value) != 0 {
			partnerFail(c, service.BadAuthRequest("仅接受一个 file 图片字段"))
			return
		}
		resource, err := svc.UploadPartnerImage(userID, form.File["file"][0])
		if err != nil {
			partnerFail(c, err)
			return
		}
		ok(c, gin.H{
			"resourceId": resource.ID, "mimeType": resource.MimeType, "size": resource.Size,
			"width": resource.Width, "height": resource.Height,
		})
	})
	group.GET("/resources/:resourceId/content", func(c *gin.Context) {
		if c.Request.URL.RawQuery != "" {
			partnerFail(c, service.BadAuthRequest("原始媒体接口不接受查询参数"))
			return
		}
		delivery, err := svc.PartnerMediaDelivery(partnerUserID(c), c.Param("resourceId"), c.GetHeader("Range"))
		if err != nil {
			partnerFail(c, err)
			return
		}
		serveResourceDelivery(c, delivery, "private, no-store", "attachment")
	})
}
