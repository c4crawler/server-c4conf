// Package entity 定义 conf 业务模块的数据结构。
package entity

import (
	"encoding/json"
	"time"
)

// Conf 配置记录实体，对应表 c4conf_conf 的表结构映射。
// 对外业务返回仅使用 conf 字段的 JSON 对象本身（ConfigObject）。
type Conf struct {
	ID          int64           `db:"id" json:"id"`
	MainKey     string          `db:"main_key" json:"main_key"`
	Conf        json.RawMessage `db:"conf" json:"conf"`
	CreatedTime time.Time       `db:"created_time" json:"created_time"`
	UpdatedTime time.Time       `db:"updated_time" json:"updated_time"`
}

// KeyValue 单字段读取的返回结构，对应 {"value": value}。
type KeyValue struct {
	Value any `json:"value"`
}
