# Youliang Engine

站点 https://ai.youliangengine.com 使用上游 1.9.2 Web、Backend 和 Agent 镜像，独立 PostgreSQL 16 和 Redis 7.4。仅在内网初始化首个管理员，关闭公开注册。代理需要支持 WebSocket 和 SSE。

在后台「站点及外观」按 brand.json 设置名称和画布助手，从 https://agi.youliangengine.com/logo.png 获取品牌原图，上传为浅色和深色 Logo。通过 API 部署时先读取当前外观配置，深合并 brand.json 并填写上传后返回的 logoResourceId 和 darkLogoResourceId，再 PATCH /api/admin/settings/appearance。不要提交凭据或资源 ID。

使用上游镜像时，在站点 Nginx 代理位置仅对 HTML 进行以下替换，避免首次加载时显示默认标题。自行构建本分支时 web/index.html 已设置品牌标题。

    proxy_set_header Accept-Encoding "";
    sub_filter_once off;
    sub_filter "影策" "Youliang Engine";
