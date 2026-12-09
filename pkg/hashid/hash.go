package hashid

import (
	"context"
	"errors"
)
import "github.com/speps/go-hashids"

// ID类型
const (
	ShareID  = iota // 分享
	UserID          // 用户
	FileID          // 文件ID
	FolderID        // 目录ID
	TagID           // 标签ID
	PolicyID        // 存储策略ID
	SourceLinkID
	GroupID
	EntityID
	AuditLogID
	NodeID
	TaskID
	DavAccountID
	PaymentID
	FileRequestID
	FileRequestSubmissionID
	WebhookID
	WebhookDeliveryID
	SmartViewID
	SpaceID
	ShareAccessLogID
	OIDCProviderID
	OIDCIdentityID
	ScrubRunID
	PersonalAccessTokenID
)

var (
	// ErrTypeNotMatch ID类型不匹配
	ErrTypeNotMatch = errors.New("mismatched ID type.")
)

type Encoder interface {
	Encode(v []int) (string, error)
	Decode(raw string, t int) (int, error)
}

// ObjectIDCtx define key for decoded hash ID.
type (
	ObjectIDCtx struct{}
	EncodeFunc  func(encoder Encoder, uid int) string
)

type hashEncoder struct {
	h *hashids.HashID
}

func New(salt string) (Encoder, error) {
	hd := hashids.NewData()
	hd.Salt = salt
	h, err := hashids.NewWithData(hd)
	if err != nil {
		return nil, err
	}

	return &hashEncoder{h: h}, nil
}

func (e *hashEncoder) Encode(v []int) (string, error) {
	id, err := e.h.Encode(v)
	if err != nil {
		return "", err
	}
	return id, nil
}

func (e *hashEncoder) Decode(raw string, t int) (int, error) {
	res, err := e.h.DecodeWithError(raw)
	if err != nil {
		return 0, err
	}

	if len(res) != 2 || res[1] != t {
		return 0, ErrTypeNotMatch
	}
	return res[0], nil
}

// EncodeUserID encode user id to hash id
func EncodeUserID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, UserID})
	return res
}

// EncodeGroupID encode group id to hash id
func EncodeGroupID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, GroupID})
	return res
}

// EncodePaymentID encode payment id to hash id
func EncodePaymentID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, PaymentID})
	return res
}

// EncodeFileID encode file id to hash id
func EncodeFileID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, FileID})
	return res
}

// EncodeAuditLogID encode audit log id to hash id
func EncodeAuditLogID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, AuditLogID})
	return res
}

// EncodeTaskID encode task id to hash id
func EncodeTaskID(encoder Encoder, uid int) string {
	res, _ := encoder.Encode([]int{uid, TaskID})
	return res
}

// EncodeEntityID encode entity id to hash id
func EncodeEntityID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, EntityID})
	return res
}

// EncodeNodeID encode node id to hash id
func EncodeNodeID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, NodeID})
	return res
}

// EncodeEntityID encode policy id to hash id
func EncodePolicyID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, PolicyID})
	return res
}

// EncodeEntityID encode share id to hash id
func EncodeShareID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, ShareID})
	return res
}

// EncodeDavAccountID encode dav account id to hash id
func EncodeDavAccountID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, DavAccountID})
	return res
}

// EncodeSourceLinkID encode source link id to hash id
func EncodeSourceLinkID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, SourceLinkID})
	return res
}

// EncodeFileRequestID encode file request id to hash id
func EncodeFileRequestID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, FileRequestID})
	return res
}

// EncodeFileRequestSubmissionID encode file request submission id to hash id
func EncodeFileRequestSubmissionID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, FileRequestSubmissionID})
	return res
}

// EncodeWebhookID encode webhook id to hash id
func EncodeWebhookID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, WebhookID})
	return res
}

// EncodeWebhookDeliveryID encode webhook delivery id to hash id
func EncodeWebhookDeliveryID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, WebhookDeliveryID})
	return res
}

// EncodeSmartViewID encodes a SmartView ID to a hash id.
func EncodeSmartViewID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, SmartViewID})
	return res
}

// EncodeSpaceID encodes a SharedSpace ID to a hash id.
func EncodeSpaceID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, SpaceID})
	return res
}

// EncodeShareAccessLogID encodes a ShareAccessLog ID to a hash id.
func EncodeShareAccessLogID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, ShareAccessLogID})
	return res
}

// EncodeOIDCProviderID encodes an OIDCProvider ID to a hash id.
func EncodeOIDCProviderID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, OIDCProviderID})
	return res
}

// EncodeOIDCIdentityID encodes an OIDCIdentity ID to a hash id.
func EncodeOIDCIdentityID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, OIDCIdentityID})
	return res
}

// EncodeScrubRunID encodes a StorageScrubRun ID to a hash id.
func EncodeScrubRunID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, ScrubRunID})
	return res
}

// EncodePersonalAccessTokenID encodes a PersonalAccessToken ID to a hash id.
func EncodePersonalAccessTokenID(encoder Encoder, id int) string {
	res, _ := encoder.Encode([]int{id, PersonalAccessTokenID})
	return res
}

func FromContext(c context.Context) int {
	return c.Value(ObjectIDCtx{}).(int)
}
