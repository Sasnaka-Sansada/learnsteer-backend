package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

var tokenRevocationChecker func(tokenHash string) bool
var tokenVersionChecker func(userID uint, tokenVersion int) bool

// SetTokenRevocationChecker registers a callback to reject explicitly logged-out JWTs.
func SetTokenRevocationChecker(fn func(tokenHash string) bool) {
	tokenRevocationChecker = fn
}

// SetTokenVersionChecker registers a callback to reject JWTs issued before a password reset.
func SetTokenVersionChecker(fn func(userID uint, tokenVersion int) bool) {
	tokenVersionChecker = fn
}

// AuthMiddleware validates the JWT token in the Authorization header
func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 1. Get the Authorization header
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Authorization header required"})
			c.Abort()
			return
		}

		// 2. Extract the token
		// Format: Bearer <token>
		parts := strings.Split(authHeader, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid authorization header format"})
			c.Abort()
			return
		}
		tokenString := parts[1]

		// 3. Parse and Validate Token
		token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
			// Validate Signing Method
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
			}

			// Get Secret
			secret := os.Getenv("JWT_SECRET")
			if secret == "" {
				return nil, fmt.Errorf("JWT_SECRET not configured on server")
			}
			return []byte(secret), nil
		})

		if err != nil || !token.Valid {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid or expired token"})
			c.Abort()
			return
		}

		// Reject explicitly logged-out tokens
		if tokenRevocationChecker != nil {
			sum := sha256.Sum256([]byte(tokenString))
			if tokenRevocationChecker(hex.EncodeToString(sum[:])) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Token has been logged out"})
				return
			}
		}

		// 4. Set Claims to Context
		if claims, ok := token.Claims.(jwt.MapClaims); ok && token.Valid {
			if tokenVersionChecker != nil {
				var userID uint
				if sub, ok := claims["sub"].(float64); ok && sub > 0 {
					userID = uint(sub)
				}
				tv := 0
				if rawTV, ok := claims["tv"].(float64); ok {
					tv = int(rawTV)
				}
				if userID == 0 || !tokenVersionChecker(userID, tv) {
					c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Token has been invalidated"})
					return
				}
			}
			// Add useful claims to context for handlers to use
			if sub, ok := claims["sub"]; ok {
				c.Set("userID", sub)
			}
			if role, ok := claims["role"]; ok {
				c.Set("role", role)
				// Also set as user_role so the quiz handler's role-based filtering works
				c.Set("user_role", role)
			}
			// Extract medium — required for quiz medium filtering (student vs admin)
			if medium, ok := claims["medium"].(string); ok {
				c.Set("user_medium", medium)
			} else {
				c.Set("user_medium", "")
			}
			// Extract stream — required for quiz stream filtering
			if stream, ok := claims["stream"].(string); ok {
				c.Set("user_stream", stream)
			} else {
				c.Set("user_stream", "")
			}
		} else {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid token claims"})
			c.Abort()
			return
		}

		c.Next()
	}
}
