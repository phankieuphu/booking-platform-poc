package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
)

const maxBody = 1 << 20

var (
	slugRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	decimalRe  = regexp.MustCompile(`^\d{1,14}(\.\d{1,6})?$`)
)

func init() {
	if v, ok := binding.Validator.Engine().(*validator.Validate); ok {
		v.RegisterTagNameFunc(func(f reflect.StructField) string {
			name := strings.SplitN(f.Tag.Get("json"), ",", 2)[0]
			if name == "-" {
				return ""
			}
			return name
		})
		_ = v.RegisterValidation("slug", func(fl validator.FieldLevel) bool { return slugRe.MatchString(fl.Field().String()) })
		_ = v.RegisterValidation("currency", func(fl validator.FieldLevel) bool { return currencyRe.MatchString(fl.Field().String()) })
		_ = v.RegisterValidation("date", func(fl validator.FieldLevel) bool {
			_, err := time.Parse(time.DateOnly, fl.Field().String())
			return err == nil
		})
		_ = v.RegisterValidation("decimal", func(fl validator.FieldLevel) bool { return decimalRe.MatchString(fl.Field().String()) })
		_ = v.RegisterValidation("timezone", func(fl validator.FieldLevel) bool {
			s := fl.Field().String()
			if s == "" || s == "Local" {
				return false
			}
			_, err := time.LoadLocation(s)
			return err == nil
		})
		_ = v.RegisterValidation("clock", func(fl validator.FieldLevel) bool {
			_, err := time.Parse("15:04", fl.Field().String())
			return err == nil
		})
	}
}

// BindJSON decodes the request body into dst and validates its `binding` tags. Unknown fields are
// rejected so typos surface as errors instead of being silently ignored.
func BindJSON(c *gin.Context, dst any) error {
	dec := json.NewDecoder(io.LimitReader(c.Request.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return NewError(http.StatusBadRequest, CodeMalformedJSON, "request body is required")
		}
		var ute *json.UnmarshalTypeError
		if errors.As(err, &ute) {
			return Invalid(Field(ute.Field, "type", "must be of type "+ute.Type.String()))
		}
		if strings.HasPrefix(err.Error(), "json: unknown field") {
			name := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return Invalid(Field(name, "unknown_field", "unknown field"))
		}
		return NewError(http.StatusBadRequest, CodeMalformedJSON, "request body is not valid JSON")
	}
	return Validate(dst)
}

// Validate runs struct validation and converts failures into field errors.
func Validate(dst any) error {
	if err := binding.Validator.ValidateStruct(dst); err != nil {
		var ves validator.ValidationErrors
		if errors.As(err, &ves) {
			fields := make([]FieldError, 0, len(ves))
			for _, fe := range ves {
				fields = append(fields, FieldError{Field: fieldPath(fe.Namespace()), Code: fe.Tag(), Message: message(fe)})
			}
			return Invalid(fields...)
		}
		return Invalid(Field("", "invalid", err.Error()))
	}
	return nil
}

func fieldPath(ns string) string {
	if i := strings.IndexByte(ns, '.'); i >= 0 {
		return ns[i+1:]
	}
	return ns
}

func message(fe validator.FieldError) string {
	switch fe.Tag() {
	case "required":
		return "is required"
	case "min", "gte":
		return "must be at least " + fe.Param()
	case "max", "lte":
		return "must be at most " + fe.Param()
	case "oneof":
		return "must be one of: " + fe.Param()
	case "email":
		return "must be a valid email address"
	case "date":
		return "must be a date in YYYY-MM-DD format"
	case "uuid":
		return "must be a UUID"
	case "decimal":
		return "must be a positive decimal number with at most 6 fractional digits"
	case "timezone":
		return "must be an IANA time zone"
	case "currency":
		return "must be an ISO 4217 currency code"
	case "slug":
		return "must contain lowercase letters, digits, and hyphens"
	case "clock":
		return "must be a time in HH:MM format"
	}
	return fmt.Sprintf("failed %s validation", fe.Tag())
}

// PathUUID reads a UUID path parameter. Malformed IDs are reported as not found.
func PathUUID(c *gin.Context, name, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		return uuid.Nil, NotFound(what)
	}
	return id, nil
}

// QueryDate reads a required YYYY-MM-DD query parameter.
func QueryDate(c *gin.Context, name string, required bool) (time.Time, bool, error) {
	s := c.Query(name)
	if s == "" {
		if required {
			return time.Time{}, false, Invalid(Field(name, "required", "is required"))
		}
		return time.Time{}, false, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, false, Invalid(Field(name, "date", "must be a date in YYYY-MM-DD format"))
	}
	return t, true, nil
}

// QueryInt reads an optional bounded integer query parameter.
func QueryInt(c *gin.Context, name string, def, min, max int) (int, error) {
	s := c.Query(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || n > max {
		return 0, Invalid(Field(name, "range", fmt.Sprintf("must be an integer between %d and %d", min, max)))
	}
	return n, nil
}

// QueryUUID reads an optional UUID query parameter.
func QueryUUID(c *gin.Context, name string) (*uuid.UUID, error) {
	s := c.Query(name)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, Invalid(Field(name, "uuid", "must be a UUID"))
	}
	return &id, nil
}

// QueryEnum reads an optional query parameter restricted to allowed values.
func QueryEnum(c *gin.Context, name string, allowed ...string) (string, error) {
	s := c.Query(name)
	if s == "" {
		return "", nil
	}
	for _, a := range allowed {
		if s == a {
			return s, nil
		}
	}
	return "", Invalid(Field(name, "oneof", "must be one of: "+strings.Join(allowed, " ")))
}
