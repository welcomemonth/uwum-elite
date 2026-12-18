package biz

import (
	"github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/welcomemonth/uwum-elite/api/kratos/admin/v1"
)

var (
	// ErrAdminNotFound error admin not found.
	ErrAdminNotFound = errors.NotFound(v1.ErrorReason_ADMIN_NOT_FOUND.String(), "admin not found")
	// ErrInvalidCredentials is returned for any failed login, regardless of
	// whether the user exists, to avoid leaking which accounts are registered.
	ErrInvalidCredentials = errors.Unauthorized(v1.ErrorReason_INVALID_CREDENTIALS.String(), "invalid credentials")
	// ErrInvalidAdminID error admin id is not a valid UUID.
	ErrInvalidAdminID = errors.BadRequest(v1.ErrorReason_INVALID_ADMIN_ID.String(), "invalid admin id")
)
