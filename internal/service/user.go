package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	userv1 "github.com/welcomemonth/uwum-elite/api/user/v1"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// 小程序用户 token 有效期。
const userTokenTTL = 2 * time.Hour

// parseUserID 将接口用户 ID 解析为 UUID，非法时返回领域错误。
func parseUserID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, userbiz.ErrInvalidUserID)
}

// convertUser 将用户 DO 转换为 DTO。
func convertUser(u *userbiz.User) *userv1.User {
	if u == nil {
		return nil
	}
	return &userv1.User{
		Id:                u.ID.String(),
		UnionId:           conv.DerefString(u.UnionID),
		Nickname:          u.Nickname,
		AvatarUrl:         u.AvatarURL,
		PhoneMasked:       mask.Phone(conv.DerefString(u.Phone)),
		Status:            u.Status,
		RegistrationCount: int32(u.RegistrationCount),
		LastLoginAt:       conv.TimestampOrNil(u.LastLoginAt),
		CreatedAt:         timestamppb.New(u.CreatedAt),
		UpdatedAt:         timestamppb.New(u.UpdatedAt),
	}
}

// convertWechatIdentity 将微信子身份 DO 转换为 DTO。
func convertWechatIdentity(ident *userbiz.WechatIdentity) *userv1.WechatIdentity {
	if ident == nil {
		return nil
	}
	return &userv1.WechatIdentity{
		Id:        ident.ID.String(),
		UserId:    ident.UserID.String(),
		AppType:   ident.AppType,
		AppId:     ident.AppID,
		Openid:    ident.OpenID,
		UnionId:   conv.DerefString(ident.UnionID),
		Nickname:  conv.DerefString(ident.Nickname),
		AvatarUrl: conv.DerefString(ident.AvatarURL),
		Meta:      conv.DerefString(ident.Meta),
		CreatedAt: timestamppb.New(ident.CreatedAt),
		UpdatedAt: timestamppb.New(ident.UpdatedAt),
	}
}

// UserService 是用户管理与小程序用户认证的传输层适配器。
type UserService struct {
	adminv1.UnimplementedUserServiceServer

	uc *userbiz.UserUsecase
}

// NewUserService 构造用户服务。
func NewUserService(uc *userbiz.UserUsecase) *UserService {
	return &UserService{uc: uc}
}

// ListUsers 查询后台用户列表（支持关键词、状态筛选与分页）。
func (s *UserService) ListUsers(ctx context.Context, req *userv1.ListUsersRequest) (*userv1.UserSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	users, err := s.uc.ListUsers(ctx, &userbiz.ListUsersQuery{
		Keyword: req.Keyword,
		Status:  req.Status,
		Offset:  int(pageToken.Offset),
		Limit:   int(req.PageSize),
	})
	if err != nil {
		return nil, err
	}
	set := &userv1.UserSet{Users: make([]*userv1.User, 0, len(users))}
	if len(users) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, u := range users {
		set.Users = append(set.Users, convertUser(u))
	}
	return set, nil
}

// GetUser 查询用户详情及微信子身份。
func (s *UserService) GetUser(ctx context.Context, req *userv1.GetUserRequest) (*userv1.UserDetail, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseUserID(req.Id)
	if err != nil {
		return nil, err
	}
	u, identities, err := s.uc.GetUser(ctx, id)
	if err != nil {
		return nil, err
	}
	detail := &userv1.UserDetail{
		User:       convertUser(u),
		Identities: make([]*userv1.WechatIdentity, 0, len(identities)),
	}
	for _, ident := range identities {
		detail.Identities = append(detail.Identities, convertWechatIdentity(ident))
	}
	return detail, nil
}

// BlockUser 封禁用户。
func (s *UserService) BlockUser(ctx context.Context, req *userv1.BlockUserRequest) (*userv1.User, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseUserID(req.Id)
	if err != nil {
		return nil, err
	}
	u, err := s.uc.BlockUser(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertUser(u), nil
}

// UnblockUser 解封用户。
func (s *UserService) UnblockUser(ctx context.Context, req *userv1.UnblockUserRequest) (*userv1.User, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseUserID(req.Id)
	if err != nil {
		return nil, err
	}
	u, err := s.uc.UnblockUser(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertUser(u), nil
}

// UpdateUserPhone 后台更新/清空用户手机号。
func (s *UserService) UpdateUserPhone(ctx context.Context, req *userv1.UpdateUserPhoneRequest) (*userv1.User, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseUserID(req.Id)
	if err != nil {
		return nil, err
	}
	u, err := s.uc.UpdateUserPhone(ctx, id, conv.StringPtr(req.Phone))
	if err != nil {
		return nil, err
	}
	return convertUser(u), nil
}

// WechatLogin 小程序静默登录（免登录）：解析微信身份并签发用户 JWT。
func (s *UserService) WechatLogin(ctx context.Context, req *userv1.WechatLoginRequest) (*userv1.WechatLoginResponse, error) {
	result, err := s.uc.WechatLogin(ctx, req.Code, conv.StringPtrOrNil(req.Nickname), conv.StringPtrOrNil(req.AvatarUrl))
	if err != nil {
		return nil, err
	}
	tokenStr, err := auth.GenerateUserToken(result.User.ID, result.Identity.ID, time.Now().Add(userTokenTTL))
	if err != nil {
		return nil, err
	}
	return &userv1.WechatLoginResponse{
		Token:     tokenStr,
		ExpiresIn: int64(userTokenTTL / time.Second),
		IsNew:     result.IsNewUser,
		User: &userv1.UserProfile{
			Id:          result.User.ID.String(),
			Nickname:    result.User.Nickname,
			AvatarUrl:   result.User.AvatarURL,
			PhoneMasked: mask.Phone(conv.DerefString(result.User.Phone)),
		},
	}, nil
}

// BindPhone 小程序用户通过微信手机号授权 code 绑定/换绑手机号。
func (s *UserService) BindPhone(ctx context.Context, req *userv1.BindPhoneRequest) (*userv1.BindPhoneResponse, error) {
	if err := auth.RequireUser(ctx); err != nil {
		return nil, err
	}
	userID := auth.UserID(ctx)
	if userID == nil {
		return nil, auth.ErrUnauthenticated
	}
	u, err := s.uc.BindPhone(ctx, *userID, req.PhoneCode)
	if err != nil {
		return nil, err
	}
	return &userv1.BindPhoneResponse{
		PhoneMasked: mask.Phone(conv.DerefString(u.Phone)),
	}, nil
}
