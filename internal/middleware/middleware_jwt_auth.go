package middleware

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// tokenRevocationChecker is an optional hook (wired in main.go) that checks
// whether a JWT (by SHA-256 hex digest) has been explicitly logged out.
var tokenRevocationChecker func(tokenHash string) bool

// SetTokenRevocationChecker registers a callback used by RequireAuth to reject logged-out tokens.
func SetTokenRevocationChecker(fn func(tokenHash string) bool) {
	tokenRevocationChecker = fn
}

// tokenVersionChecker is an optional hook (wired in main.go) that checks
// whether a JWT's "tv" claim matches the user's current token version.
var tokenVersionChecker func(userID uint, tokenVersion int) bool

// SetTokenVersionChecker registers a callback used by RequireAuth to reject tokens issued before a password reset.
func SetTokenVersionChecker(fn func(userID uint, tokenVersion int) bool) {
	tokenVersionChecker = fn
}

// activityTracker is an optional hook (wired in main.go) that updates a user's
// last_active_at timestamp (throttled in the service layer).
var activityTracker func(studentID string)

// SetActivityTracker registers a callback invoked asynchronously on authenticated requests.
func SetActivityTracker(fn func(studentID string)) {
	activityTracker = fn
}

// RequireAuth protects routes and extracts user data from the JWT
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" || !strings.HasPrefix(authHeader, "Bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Missing or invalid token"})
			return
		}

		tokenString := strings.TrimPrefix(authHeader, "Bearer ")
		secret := os.Getenv("JWT_SECRET")

		// Parse and validate the token
		token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
			return []byte(secret), nil
		})

		if err != nil || !token.Valid {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Invalid token"})
			return
		}

		// Reject tokens that have been explicitly logged out
		if tokenRevocationChecker != nil {
			sum := sha256.Sum256([]byte(tokenString))
			if tokenRevocationChecker(hex.EncodeToString(sum[:])) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Token has been logged out"})
				return
			}
		}

		// Store raw token and claims in Gin Context for downstream handlers (e.g. /auth/logout)
		c.Set("raw_token", tokenString)
		if claims, ok := token.Claims.(jwt.MapClaims); ok {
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

			c.Set("user_id", claims["sub"])
			c.Set("user_role", claims["role"])
			if iat, ok := claims["iat"].(float64); ok {
				c.Set("token_iat", int64(iat))
			}
			if exp, ok := claims["exp"].(float64); ok {
				c.Set("token_exp", int64(exp))
			}
			
			// Extract student_id (public platform identifier)
			if studentID, ok := claims["student_id"].(string); ok {
				c.Set("student_id", studentID)
				if activityTracker != nil && studentID != "" {
					go activityTracker(studentID)
				}
			} else {
				c.Set("student_id", "")
			}

			// Extract nickname (cartoon display name)
			if nickname, ok := claims["nickname"].(string); ok {
				c.Set("nickname", nickname)
			} else {
				c.Set("nickname", "")
			}

			// Safely extract the medium (fallback to empty string if missing)
			if medium, ok := claims["medium"].(string); ok {
				c.Set("user_medium", medium)
			} else {
				c.Set("user_medium", "")
			}
			//Safely extract the stream (fallback to empty string if missing)
			if stream, ok := claims["stream"].(string); ok {
				c.Set("user_stream", stream)
			} else {
				c.Set("user_stream", "")
			}
		}

		c.Next()
	}
}