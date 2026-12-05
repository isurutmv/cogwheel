# File storage

The `storage` package reads and writes files on disks: local directories, or
S3-compatible buckets. Code uses the same API on both, so switching from local
files in development to a bucket in production is a configuration change.

```go
disk := storage.Disk("public")
path, err := disk.PutUpload(ctx, "avatars", fileHeader) // "avatars/3f9c...e1.png"
url, err := disk.URL(path)                              // "/storage/avatars/3f9c...e1.png"
```

## Disks

`config/filesystems.go` lists the disks; `FILESYSTEM_DISK` picks the default:

| Disk | Driver | |
|---|---|---|
| `local` (default) | `local` | `storage/app/private`: files only the app reads |
| `public` | `local` | `storage/app/public`, served by the app at `/storage` |
| `s3` | `s3` | a bucket: `AWS_BUCKET`, `AWS_DEFAULT_REGION`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_ENDPOINT`, `AWS_URL` |

The `s3` driver speaks the S3 REST API (signed with AWS Signature V4, no SDK
needed), so it works with:

| Service | Settings |
|---|---|
| Amazon S3 | `AWS_BUCKET`, `AWS_DEFAULT_REGION` |
| Cloudflare R2 | `AWS_ENDPOINT=https://<account>.r2.cloudflarestorage.com`, `AWS_DEFAULT_REGION=auto` |
| MinIO | `AWS_ENDPOINT=http://localhost:9000` |
| DigitalOcean Spaces | `AWS_ENDPOINT=https://<region>.digitaloceanspaces.com` |
| Google Cloud Storage | `AWS_ENDPOINT=https://storage.googleapis.com` with HMAC keys |

With an endpoint set, the bucket goes in the path (`endpoint/bucket/key`); set
`PathStyle` to choose. `Prefix` keeps a disk inside a folder of the bucket.

Local disks open their directory with `os.Root`, so no path, and no symlink,
can reach outside it. Paths with `..` are refused on every disk.

## Writing and reading

```go
err := disk.Put(ctx, "reports/q3.csv", data)
err = disk.PutStream(ctx, "exports/big.zip", file, storage.PutOptions{Size: size})
path, err := disk.PutUpload(ctx, "uploads", c.FormFile("photo"))   // random name, same extension
path, err = disk.PutUploadAs(ctx, "avatars", userID+".png", fh)

data, err := disk.Read(ctx, "reports/q3.csv")       // storage.ErrNotFound if missing
r, err := disk.Get(ctx, "exports/big.zip")          // an io.ReadCloser
ok, err := disk.Exists(ctx, path)
n, err := disk.Size(ctx, path)
t, err := disk.LastModified(ctx, path)

err = disk.Copy(ctx, from, to)
err = disk.Move(ctx, from, to)
err = disk.Delete(ctx, path, other)                 // missing files are fine
files, err := disk.Files(ctx, "reports")            // directly in the folder
files, err = disk.AllFiles(ctx, "reports")          // and below it
err = disk.DeleteDirectory(ctx, "tmp")
```

Large files: S3 needs each upload's length, so pass `PutOptions.Size` to stream;
without it the body is read into memory first.

## URLs

```go
url, err := disk.URL(path)                                  // public address
link, err := disk.TemporaryURL(ctx, path, 15*time.Minute)   // works until it expires
```

- `URL` is the disk's `URL` setting plus the path: `/storage/...` for the public
  disk, or your CDN or bucket address for `s3`.
- `TemporaryURL` on `s3` is a presigned link (at most 7 days). On a local disk
  it is a signed link to the app's `/storage-temp` route, which new projects
  register; changing any part of it gives 403.

## Serving files from handlers

```go
func (ctl *InvoiceController) Download(c *http.Context) error {
	inv, err := findInvoice(c)
	if err != nil {
		return err
	}
	if err := authz.Authorize(c, "view", inv); err != nil {
		return err
	}
	return storage.Disk().Serve(c, inv.PDFPath, "invoice-"+inv.Number+".pdf")
}
```

`Serve` sets the content type, length and `Last-Modified`; a download name
makes the browser save the file.
