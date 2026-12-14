package api

import (
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/backup"
	"github.com/sud0-i/KVN-Bridge-Panel/internal/models"
	"gorm.io/gorm"
)

// downloadBackup отдаёт свежую копию базы файлом
func (s *Server) downloadBackup(c echo.Context) error {
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	dir, err := os.MkdirTemp("", "kvn-backup-*")
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Не удалось создать временный файл")
	}
	defer os.RemoveAll(dir)

	name := backup.FileName(s.now())
	path := filepath.Join(dir, name)
	if err := backup.Snapshot(s.db, path); err != nil {
		return jsonError(c, http.StatusInternalServerError, "Не удалось сделать копию базы")
	}
	return c.Attachment(path, name)
}

const maxBackupUpload = 512 << 20

// uploadBackup accepts the same SQLite file as downloadBackup.
func (s *Server) uploadBackup(c echo.Context) error {
	return s.withBackupUpload(c, func(path string) error {
		start := s.now()
		name := "kvn-before-restore-" + start.UTC().Format("20060102-150405.000000000") + ".sqlite"
		err := backup.Restore(c.Request().Context(), s.db, path, filepath.Join(s.cfg.BackupDir, name), func(tx *gorm.DB) error {
			if err := EnsureSubTokens(tx); err != nil {
				return err
			}
			return EnsureXHTTPPaths(tx)
		})
		if err != nil {
			return backupOperationError(c, err)
		}
		var nodes []models.Node
		baseline := map[string]string{}
		if err := s.db.Select("ip", "last_seen").Find(&nodes).Error; err == nil {
			for _, node := range nodes {
				baseline[node.IP] = node.LastSeen.UTC().Format(time.RFC3339Nano)
			}
		}
		return c.JSON(http.StatusOK, map[string]any{
			"previous_backup": name, "restored_at": start, "nodes": baseline,
		})
	})
}

func (s *Server) previewBackup(c echo.Context) error {
	return s.withBackupUpload(c, func(path string) error {
		plan, err := backup.InspectRestore(c.Request().Context(), s.db, path)
		if err != nil {
			return backupOperationError(c, err)
		}
		return c.JSON(http.StatusOK, plan)
	})
}

func (s *Server) withBackupUpload(c echo.Context, use func(string) error) error {
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	if !s.restoreMu.TryLock() {
		return jsonError(c, http.StatusConflict, "Файл бэкапа уже обрабатывается")
	}
	defer s.restoreMu.Unlock()

	file, err := os.CreateTemp("", "kvn-restore-*.sqlite")
	if err != nil {
		return jsonError(c, http.StatusInternalServerError, "Не удалось создать временный файл")
	}
	defer os.Remove(file.Name())
	_, copyErr := io.Copy(file, http.MaxBytesReader(c.Response(), c.Request().Body, maxBackupUpload))
	closeErr := file.Close()
	var limit *http.MaxBytesError
	if errors.As(copyErr, &limit) {
		return jsonError(c, http.StatusRequestEntityTooLarge, "Бэкап больше 512 МиБ")
	}
	if copyErr != nil || closeErr != nil {
		return jsonError(c, http.StatusBadRequest, "Не удалось прочитать файл бэкапа")
	}

	return use(file.Name())
}

func backupOperationError(c echo.Context, err error) error {
	if errors.Is(err, backup.ErrInvalidBackup) {
		return jsonError(c, http.StatusBadRequest, err.Error())
	}
	log.Printf("Ошибка обработки бэкапа: %v", err)
	return jsonError(c, http.StatusInternalServerError, "Не удалось обработать бэкап. Проверьте журнал Мастера")
}
