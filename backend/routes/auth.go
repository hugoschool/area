package routes

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/hugoschool/area/backend/models"
)

const tokenTTL = 24 * time.Hour

type credentials struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type tokenResponse struct {
	Token string `json:"token"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func makeToken(userID int64, secret string) (string, error) {
	claims := jwt.RegisteredClaims{
		Subject:   strconv.FormatInt(userID, 10),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(tokenTTL)),
	}

	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
}

func parseToken(signed, secret string) (int64, error) {
	var claims jwt.RegisteredClaims

	token, err := jwt.ParseWithClaims(signed, &claims, func(t *jwt.Token) (any, error) {
		return []byte(secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired())

	if err != nil || !token.Valid {
		return 0, errors.New("invalid token")
	}

	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil {
		return 0, err
	}
	return userID, nil
}

// RegisterHandler godoc
// @Summary Register
// @Description Creates a user from a username and a password, and returns a bearer token.
// @Tags Auth
// @Accept json
// @Produce json
// @Param credentials body credentials true "Credentials"
// @Success 201 {object} tokenResponse
// @Failure 400 {object} errorResponse
// @Failure 409 {object} errorResponse
// @Router /register [post]
func RegisterHandler(db *gorm.DB, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var creds credentials
		if !bindJSON(c, &creds, "username and password are required") {
			return
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(creds.Password), bcrypt.DefaultCost)
		if err != nil {
			writeInternalError(c)
			return
		}

		user := models.User{Username: creds.Username, PasswordHash: string(hash), Role: models.RoleUser}
		if err := db.WithContext(c.Request.Context()).Create(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) {
				writeError(c, http.StatusConflict, "username already taken")
				return
			}
			writeInternalError(c)
			return
		}

		token, err := makeToken(user.ID, jwtSecret)
		if err != nil {
			writeInternalError(c)
			return
		}
		c.JSON(http.StatusCreated, tokenResponse{Token: token})
	}
}

// LoginHandler godoc
// @Summary Login
// @Description Checks the credentials and returns a bearer token.
// @Tags Auth
// @Accept json
// @Produce json
// @Param credentials body credentials true "Credentials"
// @Success 200 {object} tokenResponse
// @Failure 400 {object} errorResponse
// @Failure 401 {object} errorResponse
// @Router /login [post]
func LoginHandler(db *gorm.DB, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var creds credentials
		if !bindJSON(c, &creds, "username and password are required") {
			return
		}

		var user models.User
		if err := db.WithContext(c.Request.Context()).Where("username = ?", creds.Username).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				writeError(c, http.StatusUnauthorized, "invalid credentials")
				return
			}
			writeInternalError(c)
			return
		}

		if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(creds.Password)) != nil {
			writeError(c, http.StatusUnauthorized, "invalid credentials")
			return
		}
		if user.IsDisabled() {
			c.JSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
			return
		}

		token, err := makeToken(user.ID, jwtSecret)
		if err != nil {
			writeInternalError(c)
			return
		}
		c.JSON(http.StatusOK, tokenResponse{Token: token})
	}
}

// AuthMiddleware requires a valid bearer token and stores the matching user in the context.
func AuthMiddleware(db *gorm.DB, jwtSecret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			abortWithError(c, http.StatusUnauthorized, "missing bearer token")
			return
		}

		userID, err := parseToken(token, jwtSecret)
		if err != nil {
			abortWithError(c, http.StatusUnauthorized, "invalid token")
			return
		}

		var user models.User
		if err := db.WithContext(c.Request.Context()).First(&user, userID).Error; err != nil {
			abortWithError(c, http.StatusUnauthorized, "invalid token")
			return
		}
		if user.IsDisabled() {
			c.AbortWithStatusJSON(http.StatusForbidden, errorResponse{Error: "account is disabled"})
			return
		}

		c.Set("user", user)
		c.Next()
	}
}

// AdminMiddleware requires the authenticated user to hold the administrator
// role. It must run after AuthMiddleware.
func AdminMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, errorResponse{Error: "missing bearer token"})
			return
		}
		if !user.IsAdmin() {
			c.AbortWithStatusJSON(http.StatusForbidden, errorResponse{Error: "administrator role required"})
			return
		}
		c.Next()
	}
}
