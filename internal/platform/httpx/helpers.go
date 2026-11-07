package httpx

import "github.com/daoyuntech/webmine/internal/kernel/errs"

func errBadParam() *errs.Error {
	return errs.New(errs.CodeBadParam, "参数校验失败")
}

func asErr(err error) *errs.Error {
	if e, ok := err.(*errs.Error); ok {
		return e
	}
	return errs.New(errs.CodeInternal, "服务器内部错误").Wrap(err)
}
