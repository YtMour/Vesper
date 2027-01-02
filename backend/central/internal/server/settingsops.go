package server

// settingsops.go — the settings REST surface (M2.14, 1Panel alert 吸纳).
// The Setting table (key/value JSON) existed since Phase 1 with no routes;
// this is its first. The alert webhook test posts from CENTRAL (the webhook
// is a panel property, not a server op — no agent round-trip).

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
	"gorm.io/datatypes"
)

func registerSettingsRoutes(s *Server, api *gin.RouterGroup) {
	g := api.Group("/settings", authsvc.Require(authsvc.PermSettingsRead))

	// every setting, key-sorted
	g.GET("", func(c *gin.Context) {
		var rows []db.Setting
		s.db.Order("key").Find(&rows)
		c.JSON(http.StatusOK, gin.H{"items": rows})
	})

	sg := g.Group("", authsvc.Require(authsvc.PermSettingsManage))

	// upsert one key. Value is raw JSON (string/number/object) — the model
	// stores datatypes.JSON, so the body's value goes in verbatim.
	sg.PUT("/:key", func(c *gin.Context) {
		key := c.Param("key")
		if key == "" || len(key) > 64 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "bad key"})
			return
		}
		var body struct {
			Value json.RawMessage `json:"value"`
		}
		_ = c.ShouldBindJSON(&body)
		if len(body.Value) == 0 {
			body.Value = json.RawMessage(`""`)
		}
		p := authsvc.PrincipalFrom(c)
		by := ""
		if p != nil {
			by = p.Name
		}
		var row db.Setting
		fresh := true
		if err := s.db.Where("key = ?", key).First(&row).Error; err == nil {
			fresh = false
		} else {
			row = db.Setting{Key: key, About: aboutForKey(key)}
		}
		row.Value = datatypes.JSON(body.Value)
		row.UpdatedBy = by
		row.UpdatedAt = time.Now()
		// GORM Save with a non-zero PK UPDATEs — a missing row would absorb
		// the write as a 0-row no-op. Fresh rows must Create.
		if fresh {
			s.db.Create(&row)
		} else {
			s.db.Save(&row)
		}
		s.settingsAudit(c, p, "settings.update", key, map[string]any{"key": key}, "success")
		c.JSON(http.StatusOK, gin.H{"status": "saved", "key": key})
	})

	// alert webhook test — central POSTs the payload itself
	sg.POST("/alert/test", func(c *gin.Context) {
		var row db.Setting
		if err := s.db.Where("key = ?", "alert.webhook_url").First(&row).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "还没配置 alert.webhook_url"})
			return
		}
		var urlStr string
		_ = json.Unmarshal(row.Value, &urlStr)
		if urlStr == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "alert.webhook_url 为空"})
			return
		}
		host, _ := os.Hostname()
		payload, _ := json.Marshal(map[string]any{
			"source":  "vesper",
			"level":   "test",
			"title":   "Vesper webhook 测试",
			"body":    "设置页的测试推送——收到这条说明 webhook 通了",
			"host":    host,
			"ts":      time.Now().Unix(),
		})
		hreq, _ := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, urlStr, bytes.NewReader(payload))
		hreq.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 8 * time.Second}
		resp, err := client.Do(hreq)
		if err != nil {
			s.settingsAudit(c, authsvc.PrincipalFrom(c), "settings.alert.test", "alert.webhook_url",
				map[string]any{"url": urlStr}, "error")
			c.JSON(http.StatusOK, gin.H{"ok": false, "error": err.Error()})
			return
		}
		defer resp.Body.Close()
		snippet, _ := io.ReadAll(resp.Body)
		if len(snippet) > 400 {
			snippet = snippet[:400]
		}
		ok := resp.StatusCode >= 200 && resp.StatusCode < 300
		s.settingsAudit(c, authsvc.PrincipalFrom(c), "settings.alert.test", "alert.webhook_url",
			map[string]any{"url": urlStr, "status": resp.StatusCode}, map[bool]string{true: "success", false: "error"}[ok])
		c.JSON(http.StatusOK, gin.H{"ok": ok, "status": resp.StatusCode, "body": string(snippet)})
	})
}

// aboutForKey gives a setting its human description on first write.
func aboutForKey(key string) string {
	switch key {
	case "alert.webhook_url":
		return "告警 webhook（1Panel alert 吸纳）：测试推送与后续告警的接收地址"
	default:
		return ""
	}
}

func (s *Server) settingsAudit(c *gin.Context, p *authsvc.Principal, action, key string, target map[string]any, result string) {
	if s.db == nil {
		return
	}
	tj, _ := json.Marshal(target)
	entry := db.AuditLog{
		ID:            newUUID(),
		TS:            time.Now(),
		ActorType:     "user",
		Source:        "web",
		Action:        action,
		Target:        tj,
		Result:        result,
		CorrelationID: "",
	}
	if p != nil {
		entry.ActorID = p.UserID
		entry.ActorName = p.DisplayName
		entry.ActorIP = p.IP
	}
	s.db.Create(&entry)
}