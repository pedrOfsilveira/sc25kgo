package server

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// handleBackup streams a zip with a consistent copy of the database
// (sc25k.db) and every run photo (photos/...). Admins only. Restoring is
// unzipping it into the data directory while the app is stopped.
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	tmpDir, err := os.MkdirTemp("", "sc25k-backup-")
	if err != nil {
		s.fail(w, r, err)
		return
	}
	defer os.RemoveAll(tmpDir)

	dbCopy := filepath.Join(tmpDir, "sc25k.db")
	if err := s.store.Backup(r.Context(), dbCopy); err != nil {
		s.fail(w, r, err)
		return
	}

	// A big photo collection can take longer than the server's default write
	// timeout to send.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))

	name := "sc25k-backup-" + time.Now().Format("2006-01-02") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("Cache-Control", "no-store")

	zw := zip.NewWriter(w)
	if err := addFileToZip(zw, dbCopy, "sc25k.db"); err != nil {
		s.log.Error("backup: database", "err", err)
		return // headers are sent; the client sees a broken download
	}
	entries, err := os.ReadDir(s.opts.PhotoDir)
	if err != nil && !os.IsNotExist(err) {
		s.log.Error("backup: list photos", "err", err)
		return
	}
	for _, e := range entries {
		if e.Type().IsRegular() && filepath.Ext(e.Name()) == ".jpg" {
			if err := addFileToZip(zw, filepath.Join(s.opts.PhotoDir, e.Name()), "photos/"+e.Name()); err != nil {
				s.log.Error("backup: photo", "file", e.Name(), "err", err)
				return
			}
		}
	}
	if err := zw.Close(); err != nil {
		s.log.Error("backup: finish zip", "err", err)
		return
	}
	s.log.Info("backup downloaded", "by", currentUser(r).Name, "photos", len(entries))
}

func addFileToZip(zw *zip.Writer, src, name string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = name
	hdr.Method = zip.Deflate
	dst, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, f)
	return err
}
