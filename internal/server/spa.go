package server

import (
	"io/fs"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
)

var spaCache sync.Map

func serveSPA(root fs.FS, c *gin.Context) {
	if cached, ok := spaCache.Load(root); ok {
		c.Data(http.StatusOK, "text/html; charset=utf-8", cached.([]byte))
		return
	}
	data, err := fs.ReadFile(root, "index.html")
	if err != nil {
		c.String(http.StatusInternalServerError, "frontend build missing")
		return
	}
	spaCache.Store(root, data)
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}
