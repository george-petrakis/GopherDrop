// Package handlers contains logic for creating and retrieving sends.
package handlers

import (
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jinzhu/gorm"

	"github.com/kek-Sec/gopherdrop/internal/config"
	"github.com/kek-Sec/gopherdrop/internal/sends"
)

const (
	// passwordHeader carries the password for reading a send without putting it in the URL.
	passwordHeader = "X-Send-Password"
	// passwordEncodedHeader carries the password percent-encoded as UTF-8. Browsers cannot send
	// arbitrary Unicode in a header value, so the bundled UI uses this one.
	passwordEncodedHeader = "X-Send-Password-Encoded"
)

const (
	textTooLargeMsg = "Text size exceeds the maximum allowed limit"
	fileTooLargeMsg = "File size exceeds the maximum allowed limit"
	bodyTooLargeMsg = "Payload exceeds the maximum allowed limit"
)

const (
	// formOverhead is the allowance for form fields and multipart framing on top of the payload.
	formOverhead = 1 << 20
	// multipartMemory is how much of a multipart form is held in memory; the rest goes to temp files.
	multipartMemory = 32 << 20
)

// requestBodyLimit returns the most bytes a create request body may have. URL-encoded forms get
// three times the payload size because percent-encoding turns one byte into three. It saturates at
// math.MaxInt64.
func requestBodyLimit(maxFileSize int64, urlEncoded bool) int64 {
	payload := maxFileSize
	if urlEncoded {
		if payload > (math.MaxInt64-formOverhead)/3 {
			return math.MaxInt64
		}
		payload *= 3
	}
	if payload > math.MaxInt64-formOverhead {
		return math.MaxInt64
	}
	return payload + formOverhead
}

// tooLargeMessage is the 413 message for a create request of the given forced type.
func tooLargeMessage(forcedType string) string {
	switch forcedType {
	case "text":
		return textTooLargeMsg
	case "file":
		return fileTooLargeMsg
	default:
		return bodyTooLargeMsg
	}
}

// capAndParseForm bounds the request body and parses form bodies before any PostForm call, so an
// oversized upload is rejected after reading about the limit instead of being buffered in full. It
// writes the error response and returns false on failure. Bodies that are neither multipart nor
// URL-encoded (raw text or binary uploads) are only bounded, not parsed.
func capAndParseForm(c *gin.Context, cfg config.Config, forcedType string) bool {
	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	urlEncoded := mediaType == "application/x-www-form-urlencoded"
	limit := requestBodyLimit(cfg.MaxFileSize, urlEncoded)

	if c.Request.ContentLength > limit {
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": tooLargeMessage(forcedType)})
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)

	var err error
	switch {
	case strings.HasPrefix(mediaType, "multipart/"):
		err = c.Request.ParseMultipartForm(multipartMemory)
	case urlEncoded:
		err = c.Request.ParseForm()
	}
	if err == nil {
		return true
	}
	if errors.As(err, new(*http.MaxBytesError)) {
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": tooLargeMessage(forcedType)})
		return false
	}
	c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid form data"})
	return false
}

// CreateSend handles creation of a new send.
// It accepts form data for type (text/file), optional password, one-time use, and expiration.
func CreateSend(cfg config.Config, db *gorm.DB) gin.HandlerFunc {
	return createSendWithType(cfg, db, "")
}

// CreateTextSend handles text send creation without requiring a type field.
func CreateTextSend(cfg config.Config, db *gorm.DB) gin.HandlerFunc {
	return createSendWithType(cfg, db, "text")
}

// CreateFileSend handles file send creation without requiring a type field.
func CreateFileSend(cfg config.Config, db *gorm.DB) gin.HandlerFunc {
	return createSendWithType(cfg, db, "file")
}

func createSendWithType(cfg config.Config, db *gorm.DB, forcedType string) gin.HandlerFunc {
	svc := sends.New(cfg, db)

	return func(c *gin.Context) {
		if !capAndParseForm(c, cfg, forcedType) {
			return
		}

		stype := strings.TrimSpace(forcedType)
		if stype == "" {
			stype = strings.TrimSpace(c.PostForm("type"))
			if stype == "" {
				stype = strings.TrimSpace(c.Query("type"))
			}
		}

		// The password is passed on raw: the service trims it and rejects a blank one.
		pw := c.PostForm("password")
		if pw == "" {
			pw = c.Query("password")
		}
		ot := firstNonEmpty(c.PostForm("onetime"), c.Query("onetime"))
		exp := firstNonEmpty(c.PostForm("expires"), c.Query("expires"))

		if stype == "" {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Type field is required"})
			return
		}

		oneTime, err := strconv.ParseBool(ot)
		if ot == "" {
			oneTime = false
		} else if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid onetime value"})
			return
		}

		var expiresIn time.Duration
		if exp != "" {
			d, err := time.ParseDuration(exp)
			if err != nil || d <= 0 {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Invalid expiration duration"})
				return
			}
			expiresIn = d
		}

		in := sends.CreateInput{
			Type:      stype,
			Password:  pw,
			OneTime:   oneTime,
			ExpiresIn: expiresIn,
		}

		switch stype {
		case "text":
			text, err := readTextPayload(c, cfg.MaxFileSize)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": textTooLargeMsg})
				return
			}
			if text == "" {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Data field is required for text type"})
				return
			}
			in.Data = []byte(text)
		case "file":
			data, name, err := readFilePayload(c, cfg.MaxFileSize)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Failed to retrieve file from form data"})
				return
			}
			in.Data = data
			in.FileName = name
		default:
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": "Unsupported send type"})
			return
		}

		created, err := svc.Create(c.Request.Context(), in)
		if err != nil {
			switch {
			case errors.Is(err, sends.ErrInvalid):
				c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			case errors.Is(err, sends.ErrTooLarge):
				msg := textTooLargeMsg
				if stype == "file" {
					msg = fileTooLargeMsg
				}
				c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, gin.H{"error": msg})
			default:
				log.Printf("create send: %v", err)
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Failed to save send"})
			}
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"hash":               created.Hash,
			"expires_at":         created.ExpiresAt.UTC().Format(time.RFC3339),
			"one_time":           strconv.FormatBool(created.OneTime),
			"password_protected": strconv.FormatBool(created.PasswordProtected),
		})
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func readTextPayload(c *gin.Context, maxSize int64) (string, error) {
	if text, ok := c.GetPostForm("data"); ok {
		return text, nil
	}

	limited := io.LimitReader(c.Request.Body, maxSize+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > maxSize {
		return "", fmt.Errorf("text payload exceeds max size")
	}

	return string(raw), nil
}

func readFilePayload(c *gin.Context, maxSize int64) ([]byte, string, error) {
	if fileHeader, err := c.FormFile("file"); err == nil {
		file, err := fileHeader.Open()
		if err != nil {
			return nil, "", err
		}
		defer file.Close()

		limited := io.LimitReader(file, maxSize+1)
		raw, err := io.ReadAll(limited)
		if err != nil {
			return nil, "", err
		}
		return raw, fileHeader.Filename, nil
	}

	limited := io.LimitReader(c.Request.Body, maxSize+1)
	raw, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", err
	}
	if len(raw) == 0 {
		return nil, "", fmt.Errorf("empty file payload")
	}

	fileName := firstNonEmpty(c.Query("filename"), c.GetHeader("X-Filename"))
	if fileName == "" {
		fileName = "upload.bin"
	}

	return raw, fileName, nil
}

// passwordFromRequest returns the password supplied for reading a send. The
// headers are preferred because query strings end up in proxy and browser logs:
// X-Send-Password-Encoded (percent-encoded UTF-8), then X-Send-Password, then
// the deprecated password query parameter. It reports an error when the encoded
// header is not valid percent-encoding.
func passwordFromRequest(c *gin.Context) (string, error) {
	if h := c.GetHeader(passwordEncodedHeader); h != "" {
		return url.PathUnescape(h)
	}
	if h := c.GetHeader(passwordHeader); h != "" {
		return h, nil
	}
	return c.Query("password"), nil
}

// GetSend handles retrieving and decrypting a send by its hash.
func GetSend(cfg config.Config, db *gorm.DB) gin.HandlerFunc {
	svc := sends.New(cfg, db)

	return func(c *gin.Context) {
		password, err := passwordFromRequest(c)
		if err != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		got, err := svc.Get(c.Request.Context(), c.Param("id"), password)
		if err != nil {
			switch {
			case errors.Is(err, sends.ErrNotFound):
				c.AbortWithStatus(http.StatusNotFound)
			case errors.Is(err, sends.ErrForbidden):
				c.AbortWithStatus(http.StatusForbidden)
			default:
				log.Printf("get send: %v", err)
				c.AbortWithStatus(http.StatusInternalServerError)
			}
			return
		}

		if got.Type == "text" {
			c.String(http.StatusOK, string(got.Data))
			return
		}
		c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, got.FileName))
		c.Data(http.StatusOK, "application/octet-stream", got.Data)
	}
}

// CheckPasswordProtection checks if a send requires a password.
func CheckPasswordProtection(db *gorm.DB) gin.HandlerFunc {
	svc := sends.New(config.Config{}, db)

	return func(c *gin.Context) {
		requires, err := svc.Check(c.Request.Context(), c.Param("id"))
		if err != nil {
			if errors.Is(err, sends.ErrNotFound) {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			c.AbortWithStatus(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, gin.H{"requiresPassword": requires})
	}
}
