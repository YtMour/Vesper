package server

// usersops.go — user & role management REST (M2.16). The tables, the RBAC
// resolution and the permission codes have existed since Phase 1 (the
// settings roadmap admitted "当前仅 SQL 直插"); this is the missing surface.
// Mutations ride the REST audit hook (action = method+route, params redacted).
//
// Guards worth naming:
//   - a user can't delete themselves;
//   - the last holder of the builtin "owner" role can't be deleted (and
//     can't leave their last role);
//   - builtin roles keep their name and can't be deleted, but their
//     permission set is editable (same as 1Panel);
//   - a role in use (user_roles rows) can't be deleted.

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/vesper/vesper/backend/central/internal/authsvc"
	"github.com/vesper/vesper/backend/central/internal/db"
)

func registerUsersRoutes(s *Server, api *gin.RouterGroup) {
	// ---- reads -----------------------------------------------------------------
	api.GET("/users", authsvc.Require(authsvc.PermUsersRead), func(c *gin.Context) {
		type roleRef struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		type userRow struct {
			ID          string     `json:"id"`
			Name        string     `json:"name"`
			DisplayName string     `json:"display_name"`
			Status      string     `json:"status"`
			TOTPSecret  bool       `json:"totp_enabled"`
			LastLoginAt *time.Time `json:"last_login_at"`
			LastLoginIP string     `json:"last_login_ip"`
			CreatedAt   time.Time  `json:"created_at"`
			Roles       []roleRef  `json:"roles"`
		}
		var users []db.User
		s.db.Order("name").Find(&users)
		var links []db.UserRole
		s.db.Find(&links)
		rolesByID := map[string]string{}
		var roles []db.Role
		s.db.Find(&roles)
		for _, r := range roles {
			rolesByID[r.ID] = r.Name
		}
		userRoles := map[string][]roleRef{}
		for _, l := range links {
			if n, ok := rolesByID[l.RoleID]; ok {
				userRoles[l.UserID] = append(userRoles[l.UserID], roleRef{ID: l.RoleID, Name: n})
			}
		}
		out := make([]userRow, 0, len(users))
		for _, u := range users {
			out = append(out, userRow{
				ID: u.ID, Name: u.Name, DisplayName: u.DisplayName, Status: u.Status,
				TOTPSecret: u.TOTPSecretEnc != nil && *u.TOTPSecretEnc != "",
				LastLoginAt: u.LastLoginAt, LastLoginIP: u.LastLoginIP, CreatedAt: u.CreatedAt,
				Roles: userRoles[u.ID],
			})
		}
		c.JSON(http.StatusOK, gin.H{"items": out})
	})

	api.GET("/roles", authsvc.Require(authsvc.PermRolesRead), func(c *gin.Context) {
		type roleRow struct {
			ID          string   `json:"id"`
			Name        string   `json:"name"`
			Builtin     bool     `json:"builtin"`
			Description string   `json:"description"`
			Permissions []string `json:"permissions"`
			UserCount   int64    `json:"user_count"`
		}
		var roles []db.Role
		s.db.Order("name").Find(&roles)
		// permission codes per role, one pass
		type rpRow struct {
			RoleID string
			Code   string
		}
		var rps []rpRow
		s.db.Table("role_permissions").
			Select("role_permissions.role_id as role_id, permissions.code as code").
			Joins("join permissions on permissions.id = role_permissions.permission_id").
			Scan(&rps)
		byRole := map[string][]string{}
		for _, r := range rps {
			byRole[r.RoleID] = append(byRole[r.RoleID], r.Code)
		}
		counts := map[string]int64{}
		var uc []struct {
			RoleID string
			N      int64
		}
		s.db.Table("user_roles").Select("role_id, count(*) as n").Group("role_id").Scan(&uc)
		for _, u := range uc {
			counts[u.RoleID] = u.N
		}
		out := make([]roleRow, 0, len(roles))
		for _, r := range roles {
			codes := byRole[r.ID]
			if codes == nil {
				codes = []string{}
			}
			out = append(out, roleRow{
				ID: r.ID, Name: r.Name, Builtin: r.Builtin, Description: r.Description,
				Permissions: codes, UserCount: counts[r.ID],
			})
		}
		c.JSON(http.StatusOK, gin.H{"items": out})
	})

	api.GET("/permissions", authsvc.Require(authsvc.PermRolesRead), func(c *gin.Context) {
		type permRow struct {
			ID     string `json:"id"`
			Code   string `json:"code"`
			Module string `json:"module"`
		}
		var perms []db.Permission
		s.db.Order("module, code").Find(&perms)
		out := make([]permRow, 0, len(perms))
		for _, p := range perms {
			out = append(out, permRow{ID: p.ID, Code: p.Code, Module: p.Module})
		}
		c.JSON(http.StatusOK, gin.H{"items": out})
	})

	// ---- user management ----------------------------------------------------------
	um := api.Group("", authsvc.Require(authsvc.PermUsersManage))

	um.POST("/users", func(c *gin.Context) {
		var body struct {
			Name        string   `json:"name"`
			DisplayName string   `json:"display_name"`
			Password    string   `json:"password"`
			RoleIDs     []string `json:"role_ids"`
		}
		_ = c.ShouldBindJSON(&body)
		if !validName(body.Name) || len(body.Password) < 6 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "用户名必填，密码至少 6 位"})
			return
		}
		var existing db.User
		if s.db.Where("name = ?", body.Name).First(&existing).Error == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "用户名已存在"})
			return
		}
		hash, err := authsvc.HashPassword(body.Password)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		u := db.User{
			ID: newUUID(), Name: body.Name, DisplayName: orDefault(body.DisplayName, body.Name),
			PasswordHash: hash, Status: "active",
		}
		if err := s.db.Create(&u).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		replaceUserRoles(s.db, u.ID, body.RoleIDs)
		c.JSON(http.StatusOK, gin.H{"status": "created", "id": u.ID})
	})

	um.PUT("/users/:id", func(c *gin.Context) {
		id := c.Param("id")
		var body struct {
			DisplayName *string `json:"display_name"`
			Status      *string `json:"status"`
			Password    *string `json:"password"`
			RoleIDs     []string `json:"role_ids"`
		}
		_ = c.ShouldBindJSON(&body)
		var u db.User
		if s.db.First(&u, "id = ?", id).Error != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		// last-owner guard: removing the last owner role from the last owner
		if body.RoleIDs != nil {
			var ownerRole db.Role
			s.db.Where("name = ?", "owner").First(&ownerRole)
			cur := roleNamesOf(s.db, u.ID) // names for the log-ish check below
			_ = cur
			if ownerRole.ID != "" && containsIDs(s.db, u.ID, ownerRole.ID) && !contains(body.RoleIDs, ownerRole.ID) {
				if lastOwners(s.db, "owner") <= 1 {
					c.JSON(http.StatusBadRequest, gin.H{"error": "这是最后一个 owner——先给别人也授一个"})
					return
				}
			}
		}
		updates := map[string]any{}
		if body.DisplayName != nil {
			updates["display_name"] = *body.DisplayName
		}
		if body.Status != nil && (*body.Status == "active" || *body.Status == "disabled" || *body.Status == "locked") {
			updates["status"] = *body.Status
		}
		if body.Password != nil && *body.Password != "" {
			if len(*body.Password) < 6 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "密码至少 6 位"})
				return
			}
			hash, err := authsvc.HashPassword(*body.Password)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
				return
			}
			updates["password_hash"] = hash
		}
		if len(updates) > 0 {
			s.db.Model(&u).Updates(updates)
		}
		if body.RoleIDs != nil {
			replaceUserRoles(s.db, id, body.RoleIDs)
		}
		c.JSON(http.StatusOK, gin.H{"status": "updated"})
	})

	um.DELETE("/users/:id", func(c *gin.Context) {
		id := c.Param("id")
		p := authsvc.PrincipalFrom(c)
		if p != nil && p.UserID == id {
			c.JSON(http.StatusBadRequest, gin.H{"error": "不能删自己"})
			return
		}
		var u db.User
		if s.db.First(&u, "id = ?", id).Error != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
			return
		}
		var ownerRole db.Role
		s.db.Where("name = ?", "owner").First(&ownerRole)
		if ownerRole.ID != "" && containsIDs(s.db, u.ID, ownerRole.ID) && lastOwners(s.db, "owner") <= 1 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "最后一个 owner 不能删"})
			return
		}
		s.db.Where("user_id = ?", id).Delete(&db.UserRole{})
		s.db.Where("user_id = ?", id).Delete(&db.ServerGrant{})
		s.db.Where("user_id = ?", id).Delete(&db.Session{})
		s.db.Delete(&u)
		c.JSON(http.StatusOK, gin.H{"status": "deleted"})
	})

	// ---- role management -------------------------------------------------------------
	rm := api.Group("", authsvc.Require(authsvc.PermRolesManage))

	rm.POST("/roles", func(c *gin.Context) {
		var body struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Codes       []string `json:"codes"`
		}
		_ = c.ShouldBindJSON(&body)
		if !validName(body.Name) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "角色名必填"})
			return
		}
		var existing db.Role
		if s.db.Where("name = ?", body.Name).First(&existing).Error == nil {
			c.JSON(http.StatusConflict, gin.H{"error": "角色名已存在"})
			return
		}
		r := db.Role{ID: newUUID(), Name: body.Name, Description: body.Description}
		if err := s.db.Create(&r).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		replaceRolePerms(s.db, r.ID, body.Codes)
		c.JSON(http.StatusOK, gin.H{"status": "created", "id": r.ID})
	})

	rm.PUT("/roles/:id", func(c *gin.Context) {
		id := c.Param("id")
		var body struct {
			Description *string  `json:"description"`
			Codes       []string `json:"codes"`
		}
		_ = c.ShouldBindJSON(&body)
		var r db.Role
		if s.db.First(&r, "id = ?", id).Error != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "角色不存在"})
			return
		}
		updates := map[string]any{}
		if body.Description != nil {
			updates["description"] = *body.Description
		}
		if len(updates) > 0 {
			s.db.Model(&r).Updates(updates)
		}
		if body.Codes != nil {
			replaceRolePerms(s.db, id, body.Codes)
		}
		c.JSON(http.StatusOK, gin.H{"status": "updated"})
	})

	rm.DELETE("/roles/:id", func(c *gin.Context) {
		id := c.Param("id")
		var r db.Role
		if s.db.First(&r, "id = ?", id).Error != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "角色不存在"})
			return
		}
		if r.Builtin {
			c.JSON(http.StatusBadRequest, gin.H{"error": "内建角色不能删（权限可以改）"})
			return
		}
		var n int64
		s.db.Table("user_roles").Where("role_id = ?", id).Count(&n)
		if n > 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "还有用户挂着这个角色"})
			return
		}
		s.db.Where("role_id = ?", id).Delete(&db.RolePermission{})
		s.db.Delete(&r)
		c.JSON(http.StatusOK, gin.H{"status": "deleted"})
	})
}

// ---- helpers ---------------------------------------------------------------------

func validName(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && len(s) <= 64
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// RoleNames is the user's role names (for the guards).
func roleNamesOf(dbx *gorm.DB, userID string) []string {
	var names []string
	dbx.Table("user_roles").
		Select("roles.name").
		Joins("join roles on roles.id = user_roles.role_id").
		Where("user_roles.user_id = ?", userID).
		Scan(&names)
	return names
}

func lastOwners(dbx *gorm.DB, roleName string) int64 {
	var n int64
	dbx.Table("user_roles").
		Select("count(distinct user_roles.user_id)").
		Joins("join roles on roles.id = user_roles.role_id").
		Where("roles.name = ?", roleName).
		Scan(&n)
	return n
}

// containsIDs reports whether userID holds roleID.
func containsIDs(dbx *gorm.DB, userID, roleID string) bool {
	var n int64
	dbx.Table("user_roles").Where("user_id = ? and role_id = ?", userID, roleID).Count(&n)
	return n > 0
}

func replaceUserRoles(dbx *gorm.DB, userID string, roleIDs []string) {
	dbx.Where("user_id = ?", userID).Delete(&db.UserRole{})
	for _, rid := range roleIDs {
		dbx.Create(&db.UserRole{UserID: userID, RoleID: rid})
	}
}

// replaceRolePerms resolves codes to permission ids (inserting missing codes
// with a module derived from the prefix) and swaps the role's set.
func replaceRolePerms(dbx *gorm.DB, roleID string, codes []string) {
	dbx.Where("role_id = ?", roleID).Delete(&db.RolePermission{})
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		var p db.Permission
		if dbx.Where("code = ?", code).First(&p).Error != nil {
			module := "other"
			if i := strings.Index(code, ":"); i > 0 {
				module = code[:i]
			}
			p = db.Permission{ID: newUUID(), Code: code, Module: module}
			dbx.Create(&p)
		}
		dbx.Create(&db.RolePermission{RoleID: roleID, PermissionID: p.ID})
	}
}