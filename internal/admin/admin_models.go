package admin

import "time"

// FeatureEvent captures student views and feature priority votes on upcoming/coming-soon modules.
type FeatureEvent struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	CreatedAt    time.Time `gorm:"index" json:"created_at"`
	FeatureKey   string    `gorm:"size:64;index;not null" json:"feature_key"`
	FeatureTitle string    `gorm:"size:120" json:"feature_title"`
	EventType    string    `gorm:"size:32;index;not null" json:"event_type"` // "view" | "vote"
	Route        string    `gorm:"size:120" json:"route"`
	UserID       uint      `gorm:"index" json:"user_id"`
	Stream       string    `gorm:"size:64" json:"stream"`
	Medium       string    `gorm:"size:32" json:"medium"`
}

func (FeatureEvent) TableName() string {
	return "feature_events"
}
