package httpx

import (
	"errors"

	"github.com/daoyuntech/webmine/internal/kernel/errs"
)

func errBadParam() *errs.Error {
	return errs.New(errs.CodeBadParam, "参数校验失败")
}

func errUnauthenticated() *errs.Error {
	return errs.New(errs.CodeUnauthenticated, "未登录或凭证缺失")
}

// asErr 把任意错误收敛为 *errs.Error；非业务错误统一 10999 并保留原因。
func asErr(err error) *errs.Error {
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	return errs.New(errs.CodeInternal, "服务器内部错误").Wrap(err)
}
