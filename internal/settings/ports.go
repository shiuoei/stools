package settings

import "errors"

type PortPreferences struct {
	TimeoutMS   int `json:"timeoutMs"`
	Concurrency int `json:"concurrency"`
	Rate        int `json:"rate"`
	IntervalMS  int `json:"intervalMs"`
}

func DefaultPorts() PortPreferences {
	return PortPreferences{TimeoutMS: 600, Concurrency: 32, Rate: 200, IntervalMS: 2000}
}
func (p PortPreferences) Validate() error {
	if p.TimeoutMS < 50 || p.TimeoutMS > 10000 || p.Concurrency < 1 || p.Concurrency > 254 || p.Rate < 1 || p.Rate > 1000 || p.IntervalMS < 500 || p.IntervalMS > 30000 {
		return errors.New("端口检测偏好超出允许范围")
	}
	return nil
}
