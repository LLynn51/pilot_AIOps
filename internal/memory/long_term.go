package memory

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"pilot/internal/config"
)

var ErrDatabaseNotInitialized = errors.New("database is not initialized")

type ConversationHistory struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	UserID    string    `json:"user_id" gorm:"type:varchar(128);index;not null"`
	SessionID string    `json:"session_id" gorm:"type:varchar(128);index;not null"`
	Role      string    `json:"role" gorm:"type:varchar(32);not null"`
	Content   string    `json:"content" gorm:"type:text;not null"`
	CreatedAt time.Time `json:"created_at"`
}

func OpenDB(ctx context.Context, cfg config.DatabaseConfig) (*gorm.DB, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?charset=utf8mb4&parseTime=True&loc=Local",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, cfg.Name)
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("connect to mysql: %w", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get mysql connection pool: %w", err)
	}
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetConnMaxLifetime(time.Duration(cfg.ConnMaxLifetimeSeconds) * time.Second)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping mysql: %w", err)
	}
	if err := db.WithContext(ctx).AutoMigrate(&ConversationHistory{}); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate mysql schema: %w", err)
	}
	return db, nil
}

func PingDB(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return ErrDatabaseNotInitialized
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

func CloseDB(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

type ConversationHistoryManager struct {
	db *gorm.DB
}

func NewConversationHistoryManager(db *gorm.DB) *ConversationHistoryManager {
	return &ConversationHistoryManager{db: db}
}

func (m *ConversationHistoryManager) SaveMessage(ctx context.Context, userID, sessionID, role, content string) error {
	if m == nil || m.db == nil {
		return ErrDatabaseNotInitialized
	}
	return m.db.WithContext(ctx).Create(&ConversationHistory{
		UserID: userID, SessionID: sessionID, Role: role, Content: content, CreatedAt: time.Now().UTC(),
	}).Error
}

func (m *ConversationHistoryManager) GetSessionHistory(ctx context.Context, userID, sessionID string, limit int) ([]ConversationHistory, error) {
	if m == nil || m.db == nil {
		return nil, ErrDatabaseNotInitialized
	}
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var history []ConversationHistory
	err := m.db.WithContext(ctx).Where("user_id = ? AND session_id = ?", userID, sessionID).
		Order("created_at DESC").Limit(limit).Find(&history).Error
	if err != nil {
		return nil, err
	}
	for left, right := 0, len(history)-1; left < right; left, right = left+1, right-1 {
		history[left], history[right] = history[right], history[left]
	}
	return history, nil
}

func (m *ConversationHistoryManager) DeleteSessionHistory(ctx context.Context, userID, sessionID string) error {
	if m == nil || m.db == nil {
		return ErrDatabaseNotInitialized
	}
	return m.db.WithContext(ctx).Where("user_id = ? AND session_id = ?", userID, sessionID).
		Delete(&ConversationHistory{}).Error
}
