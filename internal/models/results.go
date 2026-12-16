package models

// GeoResult 是持久化的出口地区结果。
type GeoResult struct {
	Country string `json:"country"`
	Region  string `json:"region,omitempty"`
	City    string `json:"city,omitempty"`
	IP      string `json:"ip,omitempty"`
	Error   string `json:"error,omitempty"`
}

// ProxyTestResult 是最近一次已提交的测活结果。
type ProxyTestResult struct {
	Valid     bool   `json:"valid"`
	LatencyMs int64  `json:"latencyMs"`
	IP        string `json:"ip,omitempty"`
	Country   string `json:"country,omitempty"`
	Region    string `json:"region,omitempty"`
	City      string `json:"city,omitempty"`
	Error     string `json:"error,omitempty"`
	CheckedAt int64  `json:"checkedAt"`
}

// BatchState 表示可跨重启查询的批测任务；中断的任务不会自动续跑。
type BatchState struct {
	ID         int64  `json:"id,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	Running    bool   `json:"running"`
	Total      int    `json:"total"`
	Done       int    `json:"done"`
	Valid      int    `json:"valid"`
	Skipped    int    `json:"skipped"`
	Invalid    int    `json:"invalid"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt,omitempty"`
}
