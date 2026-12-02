// Package codes 是数据管理层的全部状态码。
//
// 面向用户的文案由前端按当前语言翻译（见根 README「多语言」），
// 所以这里只放语言无关的 code；要填进文案的数值放在 params 里。
package codes

const (
	// 应答状态：成功
	BackendHealthy = "backend_healthy"
	ComputeHealthy = "compute_healthy"
	TaskCreated    = "task_created"
	TaskOK         = "task_ok"
	TaskResult     = "task_result"
	TaskCancelled  = "task_cancelled"
	TaskHistory    = "task_history"
)

// 转发数据处理层时的失败。
const (
	ComputeUnreachable = "compute_unreachable" // 参数 url
	ComputeTimeout     = "compute_timeout"
	ComputeBadStatus   = "compute_bad_status" // 参数 status_code
	ComputeReadFailed  = "compute_read_failed"
	ComputeInvalidJSON = "compute_invalid_json"
	ComputeNoResult    = "compute_no_result"
)

// 任务接口的错误。
const (
	TaskNotFound       = "task_not_found"       // 参数 task_id
	TaskNotReady       = "task_not_ready"       // 参数 status
	TaskCancelConflict = "task_cancel_conflict" // 参数 status
	TaskFormulaEmpty   = "task_formula_empty"
	TaskFormulaTooLong = "task_formula_too_long" // 参数 max_length
)

// 账号与会话。
const (
	UserRegistered = "user_registered"
	UserOK         = "user_ok"
	SignedIn       = "signed_in"
	SignedOut      = "signed_out"

	UserNameTaken   = "user_name_taken"
	UserNameInvalid = "user_name_invalid" // 参数 min_length、max_length
	PasswordTooWeak = "password_too_weak" // 参数 rules[]、min_length、max_bytes

	PasswordChanged          = "password_changed"
	PasswordReset            = "password_reset"
	PasswordResetQuestion    = "password_reset_question"
	SecurityQuestionUpdated  = "security_question_updated"
	CurrentPasswordIncorrect = "current_password_incorrect"
	PasswordUnchanged        = "password_unchanged"
	SecurityQuestionInvalid  = "security_question_invalid" // 参数 min_length、max_length
	SecurityAnswerInvalid    = "security_answer_invalid"   // 参数 min_length、max_bytes
	SecuritySetupIncomplete  = "security_setup_incomplete"
	PasswordResetUnavailable = "password_reset_unavailable"
	PasswordResetFailed      = "password_reset_failed"

	InvalidCredentials = "invalid_credentials"
	NotSignedIn        = "not_signed_in"
	SessionUnavailable = "session_unavailable"
	TooManyAttempts    = "too_many_attempts" // 参数 retry_after_seconds、retry_after_minutes
)

// 通用错误。
const (
	RequestInvalidBody  = "request_invalid_body"
	RequestBodyTooLarge = "request_body_too_large" // 参数 max_bytes
	EndpointNotFound    = "endpoint_not_found"     // 未知路径或不允许的方法
	InternalError       = "internal_error"
)
