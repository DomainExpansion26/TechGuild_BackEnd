package middleware

import (
	"net/http"
	"techguild-backend/utils"

	"github.com/gin-gonic/gin"
)

func ResolveClientIP(resolver *utils.IPResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Now resolve decide itself whether:
		// 1. If the request came directly from client -> it uses RemoteAddr,
		// 2. If the request came from reverse proxy -> it uses X-Forwarded-For
		// 3. If the request came from some other intermediate -> it ignores it.
		ip, err := resolver.Resolve(c.Request.RemoteAddr, c.GetHeader("X-Forwarded-For"))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Unable to resolve client ip"})
			return
		}

		ctx := utils.WithClientIP(c.Request.Context(), ip.String())
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}
