package fix

import (
	"fmt"
	"strconv"
	"strings"
)

const soh = "\x01"

type Field struct {
	Tag   string
	Value string
}

type Message struct {
	Fields  map[string]string
	Raw     string
	Version string
}

func Encode(fields []Field) string { return EncodeVersion("FIX.4.4", fields) }

func EncodeVersion(version string, fields []Field) string {
	body := encodeFields(fields)
	head := "8=" + version + soh + "9=" + strconv.Itoa(len(body)) + soh
	withoutChecksum := head + body
	sum := 0
	for _, value := range []byte(withoutChecksum) {
		sum += int(value)
	}
	return withoutChecksum + "10=" + fmt.Sprintf("%03d", sum%256) + soh
}

func encodeFields(fields []Field) string {
	var encoded strings.Builder
	for _, field := range fields {
		encoded.WriteString(field.Tag)
		encoded.WriteByte('=')
		encoded.WriteString(field.Value)
		encoded.WriteString(soh)
	}
	return encoded.String()
}

func Parse(raw string) (Message, error) {
	if len(raw) < 32 || !strings.HasSuffix(raw, soh) {
		return Message{}, fmt.Errorf("invalid FIX envelope")
	}
	version := ""
	for _, candidate := range []string{"FIX.4.4", "FIX.5.0SP2"} {
		if strings.HasPrefix(raw, "8="+candidate+soh) {
			version = candidate
			break
		}
	}
	if version == "" {
		return Message{}, fmt.Errorf("unsupported FIX BeginString")
	}
	firstEnd := strings.Index(raw, soh)
	secondRelative := strings.Index(raw[firstEnd+1:], soh)
	if secondRelative < 0 || !strings.HasPrefix(raw[firstEnd+1:], "9=") {
		return Message{}, fmt.Errorf("missing FIX body length")
	}
	bodyStart := firstEnd + 1 + secondRelative + 1
	trailerRelative := strings.LastIndex(raw, soh+"10=")
	if trailerRelative < 0 {
		return Message{}, fmt.Errorf("missing FIX checksum")
	}
	trailerStart := trailerRelative + 1
	declared, err := strconv.Atoi(raw[firstEnd+3 : bodyStart-1])
	if err != nil || declared != trailerStart-bodyStart {
		return Message{}, fmt.Errorf("invalid FIX body length")
	}
	checksumField := raw[trailerStart : len(raw)-1]
	if len(checksumField) != 6 || !strings.HasPrefix(checksumField, "10=") {
		return Message{}, fmt.Errorf("invalid FIX checksum field")
	}
	expected, err := strconv.Atoi(checksumField[3:])
	if err != nil {
		return Message{}, fmt.Errorf("invalid FIX checksum")
	}
	actual := 0
	for _, value := range []byte(raw[:trailerStart]) {
		actual += int(value)
	}
	if expected != actual%256 {
		return Message{}, fmt.Errorf("FIX checksum mismatch")
	}
	fields := map[string]string{}
	for _, item := range strings.Split(strings.TrimSuffix(raw, soh), soh) {
		parts := strings.SplitN(item, "=", 2)
		if len(parts) != 2 || parts[0] == "" {
			return Message{}, fmt.Errorf("invalid FIX field")
		}
		fields[parts[0]] = parts[1]
	}
	if fields["35"] == "" {
		return Message{}, fmt.Errorf("missing FIX message type")
	}
	return Message{Fields: fields, Raw: raw, Version: version}, nil
}
