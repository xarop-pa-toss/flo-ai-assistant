package httpapi

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

func newStaticHandler(webDir string) gin.HandlerFunc {
	absWebDir, err := filepath.Abs(webDir)
	if err != nil {
		absWebDir = webDir
	}

	return func(c *gin.Context) {
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}

		rawPath := c.Request.URL.Path
		if strings.Contains(rawPath, "\x00") || strings.Contains(rawPath, "\\") || hasDotDotSegment(rawPath) {
			c.Status(http.StatusNotFound)
			return
		}

		cleaned := path.Clean("/" + rawPath)
		if isReservedRoute(cleaned) || isBlockedAsset(cleaned) {
			c.Status(http.StatusNotFound)
			return
		}

		rel := strings.TrimPrefix(cleaned, "/")
		if rel != "" {
			if target, ok := safeJoinFile(absWebDir, rel); ok {
				http.ServeFile(c.Writer, c.Request, target)
				return
			}
		}

		indexPath, ok := safeJoinFile(absWebDir, "index.html")
		if !ok {
			c.Status(http.StatusNotFound)
			return
		}
		http.ServeFile(c.Writer, c.Request, indexPath)
	}
}

func hasDotDotSegment(rawPath string) bool {
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isReservedRoute(cleanedPath string) bool {
	return cleanedPath == "/api" ||
		strings.HasPrefix(cleanedPath, "/api/") ||
		cleanedPath == "/live" ||
		strings.HasPrefix(cleanedPath, "/live/")
}

func isBlockedAsset(cleanedPath string) bool {
	lower := strings.ToLower(cleanedPath)
	if strings.HasSuffix(lower, ".map") {
		return true
	}
	return path.Base(lower) == "server.cjs"
}

func safeJoinFile(absBase, rel string) (string, bool) {
	candidate := filepath.Join(absBase, filepath.FromSlash(rel))
	if !isWithinBase(absBase, candidate) {
		return "", false
	}

	resolvedBase, err := filepath.EvalSymlinks(absBase)
	if err != nil {
		return "", false
	}
	resolvedTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", false
	}
	if !isWithinBase(resolvedBase, resolvedTarget) {
		return "", false
	}

	info, err := os.Stat(resolvedTarget)
	if err != nil || info.IsDir() {
		return "", false
	}
	return resolvedTarget, true
}

func isWithinBase(base, target string) bool {
	relCheck, err := filepath.Rel(base, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}
