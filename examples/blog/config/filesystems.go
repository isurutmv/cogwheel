package config

import (
	"github.com/isurutmv/cogwheel/env"
	"github.com/isurutmv/cogwheel/storage"
)

// Filesystems lists the storage disks; FILESYSTEM_DISK picks the default.
// The public disk is served at /storage. The s3 disk works with Amazon S3,
// Cloudflare R2, MinIO and other S3-compatible services (set AWS_ENDPOINT).
func Filesystems() storage.Config {
	return storage.Config{
		Default: env.String("FILESYSTEM_DISK", "local"),
		Disks: map[string]storage.DiskConfig{
			"local":  {Driver: "local", Root: "storage/app/private"},
			"public": {Driver: "local", Root: "storage/app/public", URL: env.String("APP_URL", "") + "/storage"},
			"s3": {
				Driver:   "s3",
				Bucket:   env.String("AWS_BUCKET", ""),
				Region:   env.String("AWS_DEFAULT_REGION", "us-east-1"),
				Endpoint: env.String("AWS_ENDPOINT", ""),
				Key:      env.String("AWS_ACCESS_KEY_ID", ""),
				Secret:   env.String("AWS_SECRET_ACCESS_KEY", ""),
				URL:      env.String("AWS_URL", ""),
			},
		},
	}
}
