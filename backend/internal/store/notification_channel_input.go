package store

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type channelEdit struct {
	action, revision, id, name, kind string
	credential, value                string
	config                           string
}

var channelRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)
var channelTopic = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)
var hostLabel = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

func channelText(raw json.RawMessage, limit int) (string, bool) {
	value, ok := writingString(raw)
	if !ok || strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return "", false
	}
	value = documentTrim(value)
	return value, validBasicText(value, limit)
}

func channelHost(host string) bool {
	if len(host) > 253 || host == "" {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	for _, part := range strings.Split(host, ".") {
		if !hostLabel.MatchString(part) {
			return false
		}
	}
	return true
}

func channelURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || !channelHost(u.Hostname()) ||
		strings.ContainsAny(value, "\\#") || strings.IndexFunc(value, unicode.IsSpace) >= 0 || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}

// Infer the immutable channel type from an exact, complete replacement.
// Never merge a partial destination with an old recipient or server.
func channelDestination(raw json.RawMessage) (string, string, error) {
	var fields domain.JSONObject
	if json.Unmarshal(raw, &fields) != nil {
		return "", "", ErrValidation
	}
	var kind string
	config := map[string]any{}
	switch len(fields) {
	case 1:
		address, ok := channelText(fields["url"], 2000)
		if !ok || !channelURL(address) {
			return "", "", ErrValidation
		}
		kind = "WEBHOOK"
		config["url"] = address
	case 2:
		server, ok := channelText(fields["server"], 2000)
		topic, valid := channelText(fields["topic"], 64)
		if !ok || !valid || !channelURL(server) || !channelTopic.MatchString(topic) {
			return "", "", ErrValidation
		}
		kind = "NTFY"
		config["server"], config["topic"] = server, topic
	case 5:
		host, ok := channelText(fields["host"], 253)
		user, valid := channelText(fields["user"], 320)
		var port int
		if !ok || !valid || !channelHost(host) || json.Unmarshal(fields["port"], &port) != nil || port < 1 || port > 65535 {
			return "", "", ErrValidation
		}
		for _, field := range []string{"from", "to"} {
			value, ok := channelText(fields[field], 320)
			if !ok || !validDraftAddress(value) {
				return "", "", ErrValidation
			}
			config[field] = value
		}
		kind = "EMAIL"
		config["host"], config["port"], config["user"] = host, port, user
	default:
		return "", "", ErrValidation
	}
	data, err := json.Marshal(config)
	return kind, string(data), err
}

func parseChannelEdit(fields domain.JSONObject) (channelEdit, error) {
	var c channelEdit
	c.action, _ = writingString(fields["action"])
	c.revision, _ = writingString(fields["revision"])
	if !channelRevision.MatchString(c.revision) || string(fields["confirm"]) != "true" {
		return c, ErrValidation
	}
	switch c.action {
	case "create":
		if len(fields) != 7 || fields["config"] == nil || fields["type"] == nil {
			return c, ErrValidation
		}
	case "update", "delete":
		c.id, _ = writingString(fields["id"])
		if !validChannelID(c.id) {
			return c, ErrValidation
		}
		if c.action == "delete" {
			if len(fields) != 4 {
				return c, ErrValidation
			}
			return c, nil
		}
		if len(fields) != 6 && !(len(fields) == 7 && fields["config"] != nil) {
			return c, ErrValidation
		}
	default:
		return c, ErrValidation
	}
	var ok bool
	c.name, ok = channelText(fields["name"], 60)
	if !ok || c.name == "" {
		return c, ErrValidation
	}
	if raw, exists := fields["config"]; exists {
		var err error
		c.kind, c.config, err = channelDestination(raw)
		if err != nil {
			return c, err
		}
		if c.action == "create" {
			kind, _ := writingString(fields["type"])
			if kind != c.kind {
				return c, ErrValidation
			}
		}
	}
	var credential domain.JSONObject
	if json.Unmarshal(fields["secret"], &credential) != nil {
		return c, ErrValidation
	}
	c.credential, _ = writingString(credential["action"])
	if c.kind == "WEBHOOK" && c.credential != "keep" {
		return c, ErrValidation
	}
	switch c.credential {
	case "keep", "clear":
		if len(credential) != 1 {
			return c, ErrValidation
		}
	case "set":
		c.value, ok = channelText(credential["value"], 1000)
		if len(credential) != 2 || !ok || c.value == "" || c.config == "" {
			return c, ErrValidation
		}
	default:
		return c, ErrValidation
	}
	return c, nil
}
