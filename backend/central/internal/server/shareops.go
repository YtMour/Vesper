package server

// shareops.go — public file-share links (M2.16, 1Panel file share).
//
// Split of concerns: the METADATA lives in central's FileShare table
// (queryable, so the public route answers without an agent round-trip
// for the lookup); rootd only verifies the file exists and reports its
// size (file.share); content serving reuses the normal file.read op
// through runOpSync. Token: 32 hex chars.
//
// Public surface:
//   GET /share/:token            → a small dark HTML page (text inline,
//                                 binary → download link)
//   GET /share/:token?download=1 → raw bytes, Content-Disposition

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"html"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
)

const maxInlineBytes = 2 * 1024 * 1024 // above this, download-only page

func registerShareRoutes(s *Server, fo *gin.RouterGroup, foAdmin *gin.RouterGroup) {
	// list shares for this server (the files page filters by path)
	fo.GET("/shares", func(c *gin.Context) {
		var rows []db.FileShare
		s.db.Where("server_id = ?", c.Param("id")).Order("created_at desc").Limit(200).Find(&rows)
		c.JSON(http.StatusOK, gin.H{"items": rows})
	})

	// create: verify via the agent, then insert the row
	foAdmin.POST("/share", func(c *gin.Context) {
		var body struct {
			Path         string `json:"path"`
			ExpiresHours int    `json:"expires_hours"`
		}
		_ = c.ShouldBindJSON(&body)
		if body.Path == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "path 必填"})
			return
		}
		if body.ExpiresHours <= 0 {
			body.ExpiresHours = 24
		}
		serverID := c.Param("id")
		createdBy := ""
		if p := authsvc.PrincipalFrom(c); p != nil {
			createdBy = p.Name
		}
		result, status, err := s.runOpSync(c.Request.Context(), serverID, "file.share",
			map[string]any{"path": body.Path}, 30, createdBy)
		if err != nil || status != "succeeded" {
			c.JSON(http.StatusOK, gin.H{"error": errMessageOf(result, err)})
			return
		}
		size := int64(0)
		if m, ok := result.(map[string]any); ok {
			if r, ok := m["result"].(map[string]any); ok {
				if v, ok := r["size"].(float64); ok {
					size = int64(v)
				}
			}
		}
		raw := make([]byte, 16)
		rand.Read(raw)
		token := hex.EncodeToString(raw)
		row := db.FileShare{
			Token: token, ServerID: serverID, Path: body.Path, Size: size,
			CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Duration(body.ExpiresHours) * time.Hour),
			CreatedBy: createdBy,
		}
		if err := s.db.Create(&row).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "shared", "token": token, "expires_at": row.ExpiresAt})
	})

	// revoke
	foAdmin.DELETE("/shares/:token", func(c *gin.Context) {
		s.db.Where("server_id = ? and token = ?", c.Param("id"), c.Param("token")).Delete(&db.FileShare{})
		c.JSON(http.StatusOK, gin.H{"status": "revoked"})
	})
}

// registerPublicShareRoute hangs off the UNAUTHENTICATED root group.
func registerPublicShareRoute(s *Server, root *gin.RouterGroup) {
	root.GET("/share/:token", func(c *gin.Context) {
		token := c.Param("token")
		var sh db.FileShare
		if s.db.First(&sh, "token = ?", token).Error != nil {
			c.Data(http.StatusNotFound, "text/html; charset=utf-8", []byte(sharePage("链接不存在", "这个 token 没有对应的分享——删了还是打错了？", "")))
			return
		}
		if time.Now().After(sh.ExpiresAt) {
			c.Data(http.StatusGone, "text/html; charset=utf-8", []byte(sharePage("链接已过期", sh.Path+" 的分享在 "+sh.ExpiresAt.Format("2006-01-02 15:04")+" 过期了。", "")))
			return
		}
		download := c.Query("download") == "1"

		// count the hit
		s.db.Model(&db.FileShare{}).Where("token = ?", token).UpdateColumn("downloads", gorm.Expr("downloads + 1"))

		name := sh.Path
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}

		if download {
			// raw bytes via file.read's b64 channel
			result, status, err := s.runOpSync(c.Request.Context(), sh.ServerID, "file.read",
				map[string]any{"path": sh.Path}, 60, "share:"+token)
			if err != nil || status != "succeeded" {
				c.Data(http.StatusBadGateway, "text/html; charset=utf-8", []byte(sharePage("读不出文件", errMessageOf(result, err), "")))
				return
			}
			m, _ := result.(map[string]any)
			inner, _ := m["result"].(map[string]any)
			b64, _ := inner["b64"].(string)
			content, _ := inner["content"].(string)
			payload := []byte(content)
			if b64 != "" && content == "" {
				decoded := make([]byte, base64.StdEncoding.DecodedLen(len(b64)))
				n, _ := base64.StdEncoding.Decode(decoded, []byte(b64))
				payload = decoded[:n]
			}
			c.Header("Content-Disposition", "attachment; filename=\""+name+"\"")
			c.Data(http.StatusOK, "application/octet-stream", payload)
			return
		}

		// inline page: try the text channel first
		result, status, err := s.runOpSync(c.Request.Context(), sh.ServerID, "file.read",
			map[string]any{"path": sh.Path}, 60, "share:"+token)
		if err != nil || status != "succeeded" {
			c.Data(http.StatusBadGateway, "text/html; charset=utf-8", []byte(sharePage("读不出文件", errMessageOf(result, err), "")))
			return
		}
		m, _ := result.(map[string]any)
		inner, _ := m["result"].(map[string]any)
		content, _ := inner["content"].(string)
		b64, _ := inner["b64"].(string)

		meta := "路径 " + sh.Path + " · " + humanBytes(sh.Size) + " · 过期 " + sh.ExpiresAt.Format("2006-01-02 15:04")
		body := ""
		if content != "" && sh.Size <= maxInlineBytes {
			body = "<pre class=\"content\">" + html.EscapeString(content) + "</pre>"
		} else if b64 != "" && sh.Size <= maxInlineBytes {
			body = "<p class=\"hint\">二进制文件，点下面下载。</p>"
		} else {
			body = "<p class=\"hint\">文件大于 2MB，直接下载。</p>"
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(sharePage(name, meta, body)))
	})
}

func errMessageOf(result any, err error) string {
	if err != nil {
		return err.Error()
	}
	if m, ok := result.(map[string]any); ok {
		if e, ok := m["error"].(string); ok {
			return e
		}
	}
	return "任务没成功"
}

func humanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	v := float64(n)
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return strconv.FormatInt(n, 10) + " B"
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[i]
}

// sharePage is the public viewer — Vesper Midnight in one file, no asset
// requests, works over plain HTTP on any token holder's browser.
func sharePage(title, meta, body string) string {
	return `<!doctype html>
<html lang="zh-CN" class="dark">
<head>
<meta charset="UTF-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0" />
<title>` + html.EscapeString(title) + ` · Vesper 分享</title>
<style>
  :root { color-scheme: dark; }
  * { box-sizing: border-box; margin: 0; }
  body { background: #0E1017; color: #F1F0F8; font: 14px/1.6 Inter, "Noto Sans SC", system-ui, sans-serif; min-height: 100vh; }
  .wrap { max-width: 960px; margin: 0 auto; padding: 40px 24px; }
  .brand { display: flex; align-items: center; gap: 10px; margin-bottom: 28px; color: #747C90; font-size: 12px; }
  .brand b { display: flex; align-items: center; justify-content: center; width: 28px; height: 28px; border-radius: 8px; background: #8B83D6; color: #0E1017; font-size: 14px; }
  .card { background: #171A24; border: 1px solid #2A2F3E; border-radius: 12px; padding: 24px; box-shadow: 0 2px 10px -2px rgb(0 0 0 / 0.24); }
  h1 { font-size: 20px; font-weight: 600; margin-bottom: 4px; }
  .meta { color: #747C90; font-size: 12px; margin-bottom: 16px; word-break: break-all; }
  pre.content { background: #12141C; border: 1px solid #2A2F3E; border-radius: 8px; padding: 16px; overflow: auto; max-height: 60vh; font: 12px/1.7 "JetBrains Mono", monospace; white-space: pre-wrap; word-break: break-all; }
  .hint { color: #747C90; font-size: 13px; margin-bottom: 12px; }
  a.dl { display: inline-block; margin-top: 16px; padding: 8px 16px; border: 1px solid #2A2F3E; border-radius: 8px; color: #F1F0F8; text-decoration: none; font-size: 13px; transition: border-color .15s; }
  a.dl:hover { border-color: #8B83D6; }
</style>
</head>
<body>
<div class="wrap">
  <div class="brand"><b>V</b> Vesper · 文件分享</div>
  <div class="card">
    <h1>` + html.EscapeString(title) + `</h1>
    <div class="meta">` + html.EscapeString(meta) + `</div>
    ` + body + `
    <a class="dl" href="?download=1">下载</a>
  </div>
</div>
</body>
</html>`
}