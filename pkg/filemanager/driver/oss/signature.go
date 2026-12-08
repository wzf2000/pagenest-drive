package oss

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/cloudreve/Cloudreve/v4/inventory/types"
)

const (
	signatureV4   = "v4"
	maxV4Lifetime = 7 * 24 * time.Hour
)

var regionID = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidateSignatureSettings checks OSS-only settings without creating a client.
func ValidateSignatureSettings(settings *types.PolicySetting) error {
	if settings == nil || settings.OSSSignatureVersion == "" {
		return nil
	}
	if settings.OSSSignatureVersion != signatureV4 {
		return errors.New("unsupported OSS signature version")
	}
	if !regionID.MatchString(strings.TrimSpace(settings.Region)) {
		return errors.New("OSS Signature V4 requires a valid region ID (for example, cn-hangzhou)")
	}
	return nil
}

func v4TTL(expire *time.Time) (int64, error) {
	if expire == nil {
		return int64(maxV4Lifetime / time.Second), nil
	}
	remaining := time.Until(*expire)
	if remaining < time.Second {
		return 0, errors.New("OSS Signature V4 URL has no usable time remaining")
	}
	return int64(min(remaining, maxV4Lifetime) / time.Second), nil
}

func removeV4Auth(query url.Values) {
	for _, key := range []string{
		oss.HTTPParamSignatureVersion,
		oss.HTTPParamCredential,
		oss.HTTPParamDate,
		oss.HTTPParamExpiresV2,
		oss.HTTPParamSignatureV2,
		oss.HTTPParamAdditionalHeadersV2,
		oss.HTTPParamOssSecurityToken,
	} {
		query.Del(key)
	}
}
