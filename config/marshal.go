package config

import (
	"encoding/json"
	"net/url"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/klinoklaz/dddos/util"
)

type memory int

func (m *memory) Lt(value int) bool {
	return int(*m) < value
}

// (implements JSON encoding)
func (m *memory) MarshalText() ([]byte, error) {
	return []byte(util.ByteSize(int(*m))), nil
}

func (m memory) MarshalYAML() ([]byte, error) {
	return []byte(util.ByteSize(int(m))), nil
}

func (m *memory) unmarshal(
	data []byte, um func([]byte, any) error) error {
	var s string
	if err := um(data, &s); err != nil {
		return err
	}
	size, err := util.ParseByteSize(s)
	if err == nil {
		*m = memory(size)
	}
	return err
}

func (m *memory) UnmarshalJSON(data []byte) error {
	return m.unmarshal(data, json.Unmarshal)
}

func (m *memory) UnmarshalYAML(data []byte) error {
	return m.unmarshal(data, yaml.Unmarshal)
}

type duration struct {
	Val time.Duration
}

func (d *duration) valid() bool {
	return d.Val > 0
}

// (implements JSON encoding)
func (d *duration) MarshalText() ([]byte, error) {
	return []byte(d.Val.String()), nil
}

func (d duration) MarshalYAML() ([]byte, error) {
	return []byte(d.Val.String()), nil
}

func (d *duration) unmarshal(
	data []byte, um func([]byte, any) error) error {
	var s string
	if err := um(data, &s); err != nil {
		return err
	}
	p, err := time.ParseDuration(s)
	if err == nil {
		d.Val = p
	}
	return err
}

func (d *duration) UnmarshalJSON(data []byte) error {
	return d.unmarshal(data, json.Unmarshal)
}

func (d *duration) UnmarshalYAML(data []byte) error {
	return d.unmarshal(data, yaml.Unmarshal)
}

type urlurl struct {
	Val *url.URL
}

func (u urlurl) clone() urlurl {
	cln := u
	if u.Val != nil {
		cln.Val = new(url.URL)
		*cln.Val = *u.Val
		if u.Val.User != nil {
			cln.Val.User = new(url.Userinfo)
			*cln.Val.User = *u.Val.User
		}
	}
	return cln
}

func (u *urlurl) valid() bool {
	return u.Val != nil && u.Val.Host != "" && u.Val.Scheme != ""
}

func (u *urlurl) String() string {
	if u.Val == nil {
		return ""
	}
	return u.Val.String()
}

// (implements JSON encoding)
func (u *urlurl) MarshalText() ([]byte, error) {
	if u.Val == nil {
		return nil, nil
	}
	return u.Val.MarshalBinary()
}

func (u urlurl) MarshalYAML() ([]byte, error) {
	if u.Val == nil {
		return []byte(`""`), nil
	}
	return []byte(u.Val.String()), nil
}

func (u *urlurl) unmarshal(
	data []byte, um func([]byte, any) error) error {
	var s string
	if err := um(data, &s); err != nil {
		return err
	}
	if s == "" {
		return nil
	}
	p, err := url.Parse(s)
	if err == nil {
		u.Val = p
	}
	return err
}

func (u *urlurl) UnmarshalJSON(data []byte) error {
	return u.unmarshal(data, json.Unmarshal)
}

func (u *urlurl) UnmarshalYAML(data []byte) error {
	return u.unmarshal(data, yaml.Unmarshal)
}
