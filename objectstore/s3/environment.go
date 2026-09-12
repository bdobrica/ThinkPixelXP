package s3

import (
	"io"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/credentials"
	store "thinkpixelxp/objectstore"
)

// FromEnvironment reads operator-owned credential files, never artifact metadata.
// SDK users can instead supply an IAM role credentials provider to New.
func FromEnvironment() (*Client, error) {
	access, err := secretFile(os.Getenv("XP_S3_ACCESS_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	secret, err := secretFile(os.Getenv("XP_S3_SECRET_KEY_FILE"))
	if err != nil {
		return nil, err
	}
	var session string
	if path := os.Getenv("XP_S3_SESSION_TOKEN_FILE"); path != "" {
		session, err = secretFile(path)
		if err != nil {
			return nil, err
		}
	}
	return New(Config{Bucket: os.Getenv("XP_S3_BUCKET"), Region: os.Getenv("XP_S3_REGION"), Endpoint: os.Getenv("XP_S3_ENDPOINT"), PathStyle: os.Getenv("XP_S3_PATH_STYLE") == "1", AllowLoopbackHTTP: os.Getenv("XP_S3_ALLOW_LOOPBACK_HTTP") == "1", Credentials: credentials.NewStaticCredentialsProvider(access, secret, session)})
}

func secretFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", store.ErrInvalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", store.ErrInvalid
	}
	b, err := io.ReadAll(io.LimitReader(f, 8193))
	value := strings.TrimSpace(string(b))
	if err != nil || len(b) > 8192 || value == "" || strings.ContainsAny(value, "\r\n\x00") {
		return "", store.ErrInvalid
	}
	return value, nil
}
