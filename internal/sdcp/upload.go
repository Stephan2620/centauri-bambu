package sdcp

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	chunkSize     = 1 << 20
	errUploadLost = Error("The connection to the printer was lost during the upload. Try again.")
)

// tryNextPort means that nothing at this port takes uploads.
type tryNextPort struct{ error }

// Upload sends a file to the printer in 1 MiB pieces, like Elegoo Slicer.
func (c *Client) Upload(ctx context.Context, name string, file io.ReadSeeker) (err error) {
	hash := md5.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return err
	}
	if size == 0 {
		return Error("The file is empty.")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	random := make([]byte, 16)
	rand.Read(random)
	up := upload{
		name: name, md5: hex.EncodeToString(hash.Sum(nil)), uuid: hex.EncodeToString(random),
		size: size, chunk: make([]byte, chunkSize),
	}
	c.takeFileError()
	sent := false
	defer func() {
		if err != nil && sent {
			// The caller may have given up already, so the clean-up has its own time limit.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestTimeout)
			defer cancel()
			_ = c.do(ctx, CmdAbortTransfer, map[string]string{"Uuid": up.uuid, "FileName": name}, nil)
		}
	}()

	for offset := int64(0); offset < size; {
		n, err := io.ReadFull(file, up.chunk[:min(chunkSize, size-offset)])
		if err != nil {
			return err
		}
		if offset == 0 {
			err = c.firstChunk(ctx, up, n)
		} else {
			err = c.sendChunk(ctx, c.uploadPort, up, offset, n)
			if _, gone := err.(tryNextPort); gone {
				err = errUploadLost
			}
		}
		if err != nil {
			return err
		}
		sent = true
		offset += int64(n)
	}
	// A damaged file is reported as a separate message. Anything the printer sent before
	// this answer has been read when it arrives.
	_ = c.do(ctx, CmdStatus, struct{}{}, nil)
	return c.takeFileError()
}

type upload struct {
	name, md5, uuid string
	size            int64
	chunk           []byte
}

// firstChunk also finds out which port takes uploads: the sources disagree (80 or 3030).
// Uploads never run in parallel, so uploadPort needs no lock.
func (c *Client) firstChunk(ctx context.Context, up upload, n int) error {
	ports := c.UploadPorts
	if c.uploadPort != 0 {
		ports = append([]int{c.uploadPort}, slices.DeleteFunc(slices.Clone(ports), func(p int) bool { return p == c.uploadPort })...)
	}
	var err error
	for _, port := range ports {
		err = c.sendChunk(ctx, port, up, 0, n)
		if _, next := err.(tryNextPort); !next {
			c.uploadPort = port
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.Log.Info("no upload at this port", "port", port, "error", err)
	}
	return Error(fmt.Sprintf("The printer does not accept uploads (tried port %s). Restart the printer and try again.",
		strings.Trim(strings.ReplaceAll(fmt.Sprint(ports), " ", " and "), "[]")))
}

func (c *Client) sendChunk(ctx context.Context, port int, up upload, offset int64, n int) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, field := range [][2]string{
		{"Check", "1"},
		{"S-File-MD5", up.md5},
		{"Offset", strconv.FormatInt(offset, 10)},
		{"Uuid", up.uuid},
		{"TotalSize", strconv.FormatInt(up.size, 10)},
	} {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return err
		}
	}
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {multipart.FileContentDisposition("File", up.name)},
		"Content-Type":        {"application/octet-stream"},
	})
	if err != nil {
		return err
	}
	part.Write(up.chunk[:n]) // a bytes.Buffer never fails
	if err := form.Close(); err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	url := "http://" + net.JoinHostPort(c.Host, strconv.Itoa(port)) + "/uploadFile/upload"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if op, ok := errors.AsType[*net.OpError](err); ok && op.Op == "dial" {
			return tryNextPort{err}
		}
		if ctx.Err() == context.Canceled {
			return ctx.Err()
		}
		return errUploadLost
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return errUploadLost
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed:
		return tryNextPort{fmt.Errorf("HTTP %d", resp.StatusCode)}
	case resp.StatusCode/100 != 2:
		return Error(fmt.Sprintf("The printer refused the upload (HTTP %d). It does not take files while it is printing.", resp.StatusCode))
	}
	var result struct {
		Code     string `json:"code"`
		Messages []struct {
			Message json.RawMessage `json:"message"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(answer, &result); err != nil {
		return Error("The printer answered the upload with something the bridge does not understand.")
	}
	if result.Code == uploadCodeSuccess {
		return nil
	}
	detail := "code " + result.Code
	if len(result.Messages) > 0 {
		switch code := strings.Trim(string(result.Messages[0].Message), `"`); code {
		case "-1", "-2":
			detail = "a part of the file arrived in the wrong place"
		case "-3":
			detail = "it could not open the file; its storage may be full"
		default:
			detail += ", message " + code
		}
	}
	return Error("The printer refused the upload: " + detail + ". Try again.")
}
