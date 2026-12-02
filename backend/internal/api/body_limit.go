package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/1Vewton/ycsp/backend/internal/codes"
)

// maxJSONRequestBodyBytes 限制 JSON 请求体大小。
// 当前所有接口的字段都很短（昵称 32、化学式 64、安全问题 80），8 KiB 足够；
// 限制它能避免超大请求把内存打满。
const maxJSONRequestBodyBytes int64 = 8 * 1024

// requestBodyLimitMiddleware 在进入 handler 前拒绝过大的请求体。
// 对没有 Content-Length 的分块请求，MaxBytesReader 会在读取时返回错误，
// 由 writeBindError 转成同一个 request_body_too_large。
func requestBodyLimitMiddleware(limit int64) gin.HandlerFunc {
	return func(context *gin.Context) {
		if context.Request.ContentLength > limit {
			writeError(context, http.StatusRequestEntityTooLarge, codes.RequestBodyTooLarge, gin.H{
				"max_bytes": limit,
			})
			context.Abort()
			return
		}
		if context.Request.Body != nil {
			context.Request.Body = http.MaxBytesReader(
				context.Writer, context.Request.Body, limit,
			)
		}
		context.Next()
	}
}

// writeBindError 把 JSON 绑定错误转成可翻译 code。
// 超过 MaxBytesReader 上限时单独报“请求体太大”，其余仍按格式错误处理。
func writeBindError(context *gin.Context, err error) {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		writeError(context, http.StatusRequestEntityTooLarge, codes.RequestBodyTooLarge, gin.H{
			"max_bytes": maxBytesError.Limit,
		})
		return
	}
	writeError(context, http.StatusBadRequest, codes.RequestInvalidBody, nil)
}
