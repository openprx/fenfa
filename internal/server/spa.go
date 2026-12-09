package server

import (
	"io/fs"
	"net/http"

	"github.com/gin-gonic/gin"
)

// serveSPA returns the embedded single-page app shell so client-side routes
// such as /products/:slug render on a hard refresh.
func serveSPA(root fs.FS, c *gin.Context) {
	data, err := fs.ReadFile(root, "index.html")
	if err != nil {
		c.String(http.StatusInternalServerError, "frontend build missing")
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}
