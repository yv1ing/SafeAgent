package console

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	access "github.com/yv1ing/SafeAgent/internal/service/access"
)

const internalErrorCode = "internal_error"

// APIError is the body of every failed request. Message is English prose for people reading raw
// responses; clients localize on Code.
type APIError struct {
	Code    string `json:"code" required:"true"`
	Message string `json:"message" required:"true"`
}

// failure is an outcome decided by the transport itself rather than by a use case.
type failure struct {
	status int
	code   string
}

func (value failure) Error() string { return value.code }

var (
	errInvalidRequest         = failure{http.StatusBadRequest, "invalid_request"}
	errInvalidOrigin          = failure{http.StatusForbidden, "invalid_origin"}
	errUnauthenticated        = failure{http.StatusUnauthorized, "unauthenticated"}
	errPasswordChangeRequired = failure{http.StatusForbidden, "password_change_required"}
	errRateLimited            = failure{http.StatusTooManyRequests, "rate_limited"}
)

var kindStatus = map[access.Kind]int{
	access.KindInvalid:         http.StatusBadRequest,
	access.KindUnauthenticated: http.StatusUnauthorized,
	access.KindForbidden:       http.StatusForbidden,
	access.KindNotFound:        http.StatusNotFound,
	access.KindConflict:        http.StatusConflict,
}

// resolve maps an error onto the status and code sent to the client. Anything unrecognized is an
// internal error whose detail stays in the server log.
func resolve(err error) (int, string) {
	var expected *access.Failure
	if errors.As(err, &expected) {
		if status, found := kindStatus[expected.Kind]; found {
			return status, expected.Code
		}
	}
	var direct failure
	if errors.As(err, &direct) {
		return direct.status, direct.code
	}
	return http.StatusInternalServerError, internalErrorCode
}

func writeError(ctx *gin.Context, err error) {
	status, code := resolve(err)
	ctx.AbortWithStatusJSON(status, APIError{Code: code, Message: messageFor(code)})
}

func messageFor(code string) string {
	if message, found := errorMessages[code]; found {
		return message
	}
	return errorMessages[internalErrorCode]
}

var errorMessages = map[string]string{
	"internal_error":              "The server cannot complete the request.",
	"invalid_request":             "The request is malformed.",
	"invalid_origin":              "The request did not originate from the console.",
	"unauthenticated":             "The session is missing or has expired.",
	"password_change_required":    "The password must be changed before any other operation.",
	"forbidden":                   "The action is not permitted.",
	"not_found":                   "The resource does not exist.",
	"rate_limited":                "The request rate limit has been reached.",
	"version_conflict":            "The record was modified concurrently. Reload the page and retry.",
	"version_required":            "The current record version is required.",
	"invalid_credentials":         "The username or password is incorrect.",
	"weak_password":               "The password must contain 14 to 72 bytes with lower case, upper case and digits.",
	"invalid_username":            "The username must contain 1 to 64 letters, digits, dots, underscores or hyphens.",
	"username_taken":              "The username is already in use.",
	"cannot_demote_self":          "An account cannot disable or demote itself.",
	"invalid_name":                "The name must contain 1 to 120 characters and no control characters.",
	"invalid_label":               "The label is too long or contains control characters.",
	"invalid_retention_days":      "The retention period must be between 0 and 3650 days; auxiliary retention is limited to 90 days.",
	"invalid_limit":               "A limit or threshold is negative or outside its permitted range.",
	"invalid_stream_review":       "The stream review window is outside its permitted range.",
	"invalid_policy":              "The policy document is invalid.",
	"invalid_decision_model":      "The decision model configuration is invalid.",
	"invalid_format":              "The protocol format is not supported.",
	"invalid_provider":            "The provider is not supported.",
	"invalid_currency":            "The currency is not supported.",
	"invalid_endpoint":            "The endpoint must be an HTTP or HTTPS URL without credentials, query or fragment.",
	"invalid_timeout":             "A timeout is outside its permitted range.",
	"invalid_header":              "A header name or value is invalid or reserved.",
	"invalid_model":               "The model name is invalid, already used, or of a kind the provider cannot serve.",
	"invalid_kind":                "The model kind must be generation, embedding or moderation.",
	"model_name_taken":            "A model with this upstream name already exists for the provider.",
	"channel_name_taken":          "A channel with this name already exists for the provider.",
	"invalid_price":               "A model price is negative or above its maximum.",
	"invalid_secret":              "The secret is empty, too long or contains line breaks.",
	"upstream_unreachable":        "The upstream could not be reached.",
	"upstream_rejected":           "The upstream refused the discovery request.",
	"upstream_listing_incomplete": "The upstream model listing did not terminate cleanly.",
	"invalid_targets":             "Each target must name a channel and a model of the same provider with a shared format, use one kind, and not repeat.",
	"invalid_aliases":             "An alias is empty, duplicated, equal to the route name or over the limit.",
	"route_name_taken":            "A route with this name or alias already exists in the project.",
	"builtin_provider":            "A built-in provider cannot be deleted.",
	"not_builtin_provider":        "Only a built-in provider can be reset to its catalog definition.",
	"invalid_endpoints":           "The provider endpoint catalog is empty or malformed.",
	"impact_requires_acknowledge": "Routes, channels or catalog models still reference this record. Review the impact and confirm the deletion.",
	"approval_not_pending":        "The approval is not pending.",
	"approval_hash_mismatch":      "The approval does not match the policy version it is linked to.",
	"approval_expired":            "The approval has expired.",
	"task_not_open":               "The task is not open.",
	"task_busy":                   "A call is still running on this task.",
	"annotation_kind_invalid":     "The correction kind is not supported.",
	"annotation_subject_invalid":  "The correction subject type is not supported.",
	"annotation_reason_invalid":   "A correction requires a reason of at most 500 characters.",
	"annotation_merge_task_only":  "Only a task can be merged into another task.",
	"annotation_same_task":        "The source and target tasks are the same.",
	"annotation_merge_cycle":      "The merge would create a cycle with an earlier correction.",

	"invalid_rule":         "The rule is invalid.",
	"rule_limit_reached":   "The project has reached its rule limit.",
	"invalid_window":       "The window must be 24h, 7d or 30d.",
	"invalid_bucket":       "The bucket does not fit the window.",
	"invalid_group":        "The group must be model or agent_key.",
	"invalid_state":        "The state filter is not recognized.",
	"invalid_severity":     "The severity must be info, medium or high.",
	"invalid_cursor":       "The pagination cursor is malformed.",
	"invalid_role":         "The role must be agent, user or service.",
	"invalid_project_role": "The project role must be admin, approver or viewer.",
	"last_project_admin":   "A project must keep at least one administrator.",
	"self_approval":        "A request cannot be approved or denied by its submitter.",
	"invalid_lane":         "The lane filter is not recognized.",
	"invalid_operation":    "The operation filter is not recognized.",
	"invalid_purpose":      "The purpose filter is not recognized.",
	"invalid_outcome":      "The outcome filter is not recognized.",
}

// ErrorMessages returns a copy of the public error catalogue for the documentation generator.
func ErrorMessages() map[string]string {
	messages := make(map[string]string, len(errorMessages))
	for code, message := range errorMessages {
		messages[code] = message
	}
	return messages
}
