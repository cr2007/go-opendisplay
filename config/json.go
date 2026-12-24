package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type field struct{ key, val string }

type jsonPacket struct {
	id, name string
	fields   []field
}

//go:noinline
func dec[T uint8 | uint16 | uint32 | uint64](v T) string { return strconv.FormatUint(uint64(v), 10) }

//go:noinline
func hx[T uint8 | uint16 | uint32 | uint64](v T) string { return fmt.Sprintf("0x%x", v) }

//go:noinline
func hx2(v uint8) string { return fmt.Sprintf("0x%02x", v) }

//go:noinline
func hexBytes(b []byte) string { return "0x" + hex.EncodeToString(b) }

// ExportJSON encodes c in the Config Builder JSON format, byte for byte as
// py-opendisplay config_to_json with json.dumps(indent=2). The output holds the
// encryption key of packet 0x27 in plain hex, as the Python format does.
func ExportJSON(c *Config) ([]byte, error) {
	missingRequired := c.System == nil || c.Manufacturer == nil || c.Power == nil
	if missingRequired {
		return nil, errors.New("config is missing required packets")
	}
	var pk []jsonPacket
	add := func(id, name string, f ...field) { pk = append(pk, jsonPacket{id, name, f}) }

	s := c.System
	add("1", "system_config",
		field{"ic_type", dec(s.ICType)},
		field{"communication_modes", hx(s.CommunicationModes)},
		field{"device_flags", hx(s.DeviceFlags)},
		field{"pwr_pin", hx2(s.PwrPin)},
		field{"pwr_pin_2", hx2(s.PwrPin2)},
		field{"pwr_pin_3", hx2(s.PwrPin3)},
		field{"reserved", "0x0"})

	m := c.Manufacturer
	add("2", "manufacturer_data",
		field{"manufacturer_id", dec(m.ManufacturerID)},
		field{"board_type", dec(m.BoardType)},
		field{"board_revision", hx(m.BoardRevision)},
		field{"simple_config_driver_index", dec(m.SimpleConfigDriverIndex)},
		field{"simple_config_display_index", dec(m.SimpleConfigDisplayIndex)},
		field{"simple_config_power_index", dec(m.SimpleConfigPowerIndex)},
		field{"simple_config_configured_at", dec(m.SimpleConfigConfiguredAt)},
		field{"reserved", "0x0"})

	p := c.Power
	add("4", "power_option",
		field{"power_mode", dec(p.PowerMode)},
		field{"battery_capacity_mah", hx(p.BatteryMAh())},
		field{"sleep_timeout_ms", hx(p.SleepTimeoutMs)},
		field{"tx_power", hx(p.TxPower)},
		field{"sleep_flags", hx(p.SleepFlags)},
		field{"battery_sense_pin", hx(p.BatterySensePin)},
		field{"battery_sense_enable_pin", hx(p.BatterySenseEnablePin)},
		field{"battery_sense_flags", hx(p.BatterySenseFlags)},
		field{"capacity_estimator", dec(p.CapacityEstimator)},
		field{"voltage_scaling_factor", hx(p.VoltageScalingFactor)},
		field{"deep_sleep_current_ua", hx(p.DeepSleepCurrentUA)},
		field{"deep_sleep_time_seconds", hx(p.DeepSleepTimeSeconds)},
		field{"charge_enable_pin", hx(p.ChargeEnablePin)},
		field{"charge_state_pin", hx(p.ChargeStatePin)},
		field{"charger_flags", hx(p.ChargerFlags)},
		field{"min_wake_time_seconds", hx(p.MinWakeTimeSeconds)},
		field{"screen_timeout_seconds", hx(p.ScreenTimeoutSeconds)},
		field{"reserved", hexBytes(p.Reserved[:])})

	for _, d := range c.Displays {
		f := []field{
			{"instance_number", hx(d.InstanceNumber)},
			{"display_technology", dec(d.DisplayTechnology)},
			{"panel_ic_type", dec(d.PanelICType)},
			{"pixel_width", hx(d.PixelWidth)},
			{"pixel_height", hx(d.PixelHeight)},
			{"active_width_mm", hx(d.ActiveWidthMm)},
			{"active_height_mm", hx(d.ActiveHeightMm)},
			{"legacy_tagtype", hx(d.TagType)},
			{"rotation", dec(d.Rotation)},
			{"reset_pin", hx(d.ResetPin)},
			{"busy_pin", hx(d.BusyPin)},
			{"dc_pin", hx(d.DCPin)},
			{"cs_pin", hx2(d.CSPin)},
			{"data_pin", hx(d.DataPin)},
			{"partial_update_support", dec(d.PartialUpdateSupport)},
			{"color_scheme", dec(d.ColorScheme)},
			{"transmission_modes", hx(d.TransmissionModes)},
			{"clk_pin", hx(d.ClkPin)},
		}
		for i, pin := range d.ReservedPins {
			f = append(f, field{fmt.Sprintf("reserved_pin_%d", i+2), hx(pin)})
		}
		f = append(f, field{"full_update_mC", hx(d.FullUpdateMC)}, field{"reserved", hexBytes(d.Reserved[:])})
		add("32", "display", f...)
	}

	for _, l := range c.LEDs {
		add("33", "led",
			field{"instance_number", hx(l.InstanceNumber)},
			field{"led_type", dec(l.LedType)},
			field{"led_1_r", hx(l.Led1R)},
			field{"led_2_g", hx(l.Led2G)},
			field{"led_3_b", hx(l.Led3B)},
			field{"led_4", hx(l.Led4)},
			field{"led_flags", hx(l.LedFlags)},
			field{"reserved", "0x0"})
	}

	for _, s := range c.Sensors {
		add("35", "sensor",
			field{"instance_number", hx(s.InstanceNumber)},
			field{"sensor_type", dec(s.SensorType)},
			field{"bus_id", hx(s.BusID)},
			field{"i2c_addr_7bit", hx2(s.I2CAddr7Bit)},
			field{"msd_data_start_byte", hx(s.MSDDataStartByte)},
			field{"reserved", "0x0"})
	}

	for _, b := range c.DataBuses {
		add("36", "databus",
			field{"instance_number", hx(b.InstanceNumber)},
			field{"bus_type", dec(b.BusType)},
			field{"pin_1", hx(b.Pin1)},
			field{"pin_2", hx(b.Pin2)},
			field{"pin_3", hx(b.Pin3)},
			field{"pin_4", hx(b.Pin4)},
			field{"pin_5", hx(b.Pin5)},
			field{"pin_6", hx(b.Pin6)},
			field{"pin_7", hx(b.Pin7)},
			field{"bus_speed_hz", hx(b.BusSpeedHz)},
			field{"bus_flags", hx(b.BusFlags)},
			field{"pullups", hx(b.Pullups)},
			field{"pulldowns", hx(b.Pulldowns)},
			field{"reserved", "0x0"})
	}

	for _, b := range c.BinaryInputs {
		f := []field{
			{"instance_number", hx(b.InstanceNumber)},
			{"input_type", dec(b.InputType)},
			{"display_as", dec(b.DisplayAs)},
		}
		for i, pin := range b.ReservedPins {
			f = append(f, field{fmt.Sprintf("reserved_pin_%d", i+1), hx(pin)})
		}
		f = append(f,
			field{"input_flags", hx(b.InputFlags)},
			field{"invert", hx(b.Invert)},
			field{"pullups", hx(b.Pullups)},
			field{"pulldowns", hx(b.Pulldowns)},
			field{"button_data_byte_index", hx(b.ButtonDataByteIndex)},
			field{"power_off_flags", hx(b.PowerOffFlags)},
			field{"power_off_hold_sec", hx(b.PowerOffHoldSec)},
			field{"reserved", hexBytes(b.Reserved[:])})
		add("37", "binary_input", f...)
	}

	if w := c.Wifi; w != nil {
		add("38", "wifi_config",
			field{"ssid", cString(w.SSID[:])},
			field{"password", cString(w.Password[:])},
			field{"encryption_type", dec(w.EncryptionType)},
			field{"server_url", cString(w.ServerURL[:])},
			field{"server_port", hx(w.ServerPort)},
			field{"reserved", "0x0"})
	}

	if s := c.Security; s != nil {
		add("39", "security_config",
			field{"encryption_enabled", dec(s.EncryptionEnabled)},
			field{"encryption_key", hex.EncodeToString(s.EncryptionKey[:])},
			field{"session_timeout_seconds", dec(s.SessionTimeoutSeconds)},
			field{"flags", hx2(s.Flags)},
			field{"reset_pin", hx2(s.ResetPin)},
			field{"reserved", "0x0"})
	}

	for _, t := range c.TouchControllers {
		add("40", "touch_controller",
			field{"instance_number", hx(t.InstanceNumber)},
			field{"touch_ic_type", dec(t.TouchICType)},
			field{"bus_id", hx2(t.BusID)},
			field{"i2c_addr_7bit", hx2(t.I2CAddr7Bit)},
			field{"int_pin", hx2(t.IntPin)},
			field{"rst_pin", hx2(t.RstPin)},
			field{"display_instance", hx(t.DisplayInstance)},
			field{"flags", hx2(t.Flags)},
			field{"poll_interval_ms", dec(t.PollIntervalMs)},
			field{"touch_data_start_byte", dec(t.TouchDataStartByte)},
			field{"reserved", "0x0"})
	}

	for _, b := range c.Buzzers {
		add("41", "passive_buzzer",
			field{"instance_number", hx(b.InstanceNumber)},
			field{"drive_pin", hx(b.DrivePin)},
			field{"enable_pin", hx2(b.EnablePin)},
			field{"flags", hx2(b.Flags)},
			field{"duty_percent", dec(b.DutyPercent)},
			field{"reserved", "0x0"})
	}

	for _, n := range c.NFC {
		add("42", "nfc_config",
			field{"instance_number", hx(n.InstanceNumber)},
			field{"nfc_ic_type", dec(n.NfcICType)},
			field{"bus_instance", hx(n.BusInstance)},
			field{"flags", hx(n.Flags)},
			field{"field_detect_pin", hx2(n.FieldDetectPin)},
			field{"field_detect_mode", dec(n.FieldDetectMode)},
			field{"field_detect_active", dec(n.FieldDetectActive)},
			field{"field_detect_debounce_ms", hx(n.FieldDetectDebounceMs)},
			field{"power_pin", hx2(n.PowerPin)},
			field{"power_active", dec(n.PowerActive)},
			field{"power_on_delay_ms", hx(n.PowerOnDelayMs)},
			field{"power_off_delay_ms", hx(n.PowerOffDelayMs)},
			field{"adv_button_byte_index", dec(n.AdvButtonByteIndex)},
			field{"adv_button_button_id", hx(n.AdvButtonButtonID)},
			field{"reserved_pin_1", hx(n.ReservedPin1)},
			field{"reserved_pin_2", hx(n.ReservedPin2)},
			field{"reserved", "0x0"})
	}

	for _, f := range c.Flash {
		add("43", "flash_config",
			field{"instance_number", hx(f.InstanceNumber)},
			field{"flash_ic_type", dec(f.FlashICType)},
			field{"bus_instance", hx(f.BusInstance)},
			field{"flags", hx(f.Flags)},
			field{"mosi_pin", hx2(f.MOSIPin)},
			field{"sck_pin", hx2(f.SCKPin)},
			field{"cs_pin", hx2(f.CSPin)},
			field{"power_pin", hx2(f.PowerPin)},
			field{"power_active", dec(f.PowerActive)},
			field{"power_on_delay_ms", hx(f.PowerOnDelayMs)},
			field{"power_off_delay_ms", hx(f.PowerOffDelayMs)},
			field{"mode", hx(f.Mode)},
			field{"reserved", "0x0"})
	}

	if e := c.DataExtended; e != nil {
		add("44", "data_extended",
			field{"manufacturer_name", cString(e.ManufacturerName[:])},
			field{"model_name", cString(e.ModelName[:])},
			field{"serial_number", cString(e.SerialNumber[:])},
			field{"friendly_name", cString(e.FriendlyName[:])},
			field{"device_location", cString(e.DeviceLocation[:])},
			field{"device_id", cString(e.DeviceID[:])},
			field{"custom_string_1", cString(e.CustomString1[:])},
			field{"custom_string_2", cString(e.CustomString2[:])},
			field{"custom_string_3", cString(e.CustomString3[:])})
	}

	// Step 1: Write the JSON text in the key order of Python.
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\n  \"version\": %d,\n  \"minor_version\": 1,\n  \"packets\": [", c.Version)
	for i, p := range pk {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "\n    {\n      \"id\": %s,\n      \"name\": %s,\n      \"fields\": {", pyQuote(p.id), pyQuote(p.name))
		for j, f := range p.fields {
			if j > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "\n        %s: %s", pyQuote(f.key), pyQuote(f.val))
		}
		b.WriteString("\n      }\n    }")
	}
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	fmt.Fprintf(&b, "\n  ],\n  \"exported_at\": %s,\n  \"exported_by\": \"py-opendisplay\"", pyQuote(at))
	if len(c.LengthPrefixed) > 0 {
		b.WriteString(",\n  \"length_prefixed_packets\": [")
		for i, p := range c.LengthPrefixed {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "\n    {\n      \"number\": %d,\n      \"id\": \"%d\",\n      \"body\": \"%s\"\n    }",
				p.Number, p.Type, hexBytes(p.Body))
		}
		b.WriteString("\n  ]")
	}
	if len(c.FindMyRaw) > 0 {
		fmt.Fprintf(&b, ",\n  \"findmy_config_raw\": \"%s\"", hexBytes(c.FindMyRaw))
	}
	if len(c.UnparsedTail) > 0 {
		fmt.Fprintf(&b, ",\n  \"unparsed_tail\": \"%s\"", hexBytes(c.UnparsedTail))
	}
	b.WriteString("\n}")
	return b.Bytes(), nil
}

// pyQuote gives s as a JSON string with ASCII escapes, as Python json.dumps does.
func pyQuote(s string) string {
	// Step 1: write each rune, escaped as Python does.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		// Step 1.1: keep ASCII, write other runes as \u.
		case r >= 0x20 && r <= 0x7e:
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		}
	}
	b.WriteByte('"')
	return b.String()
}

// ImportJSON decodes a Config Builder JSON document with the rules and defaults
// of py-opendisplay config_from_json. It needs system, manufacturer, power and a
// display. A set key not of 16 bytes fails. A value too big for its field
// fails, but some 8-bit fields keep the low 8 bits.
func ImportJSON(data []byte) (*Config, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	c := &Config{Version: 1}
	if raw, ok := top["version"]; ok {
		v, err := pyInt(decodeAny(raw))
		notUint8 := err != nil || v < 0 || v > 0xFF
		if notUint8 {
			return nil, fmt.Errorf("version must be an integer 0..255")
		}
		c.Version = uint8(v)
	}
	if err := c.importPackets(top); err != nil {
		return nil, err
	}
	if m := c.missing(true); len(m) > 0 {
		return nil, fmt.Errorf("missing required packet(s): %s", strings.Join(m, ", "))
	}
	if err := c.importRaw(top); err != nil {
		return nil, err
	}
	return c, nil
}

// importPackets decodes the "packets" list of top into c. A missing list is no
// error.
func (c *Config) importPackets(top map[string]json.RawMessage) error {
	raw, ok := top["packets"]
	if !ok {
		return nil
	}
	packets, ok := decodeAny(raw).([]any)
	if !ok {
		return errors.New("packets is not a list")
	}
	for _, item := range packets {
		if err := c.importItem(item); err != nil {
			return err
		}
	}
	return nil
}

// importItem adds one entry of the JSON "packets" list to c.
func (c *Config) importItem(item any) error {
	pkt, ok := item.(map[string]any)
	if !ok {
		return errors.New("packet is not an object")
	}
	id, err := pyIntID(pkt["id"])
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if f, present := pkt["fields"]; present {
		if fields, ok = f.(map[string]any); !ok {
			return fmt.Errorf("packet %d: fields is not an object", id)
		}
	}
	r := &fieldReader{f: fields}
	c.importPacket(id, r)
	return r.err
}

// importRaw decodes the FindMy bytes, the length-prefixed packets and the
// unparsed tail of top into c. It skips a key that is missing or null.
func (c *Config) importRaw(top map[string]json.RawMessage) (err error) {
	if raw, ok := top["findmy_config_raw"]; ok && !isNull(raw) {
		if c.FindMyRaw, err = parseFindMyRaw(decodeAny(raw)); err != nil {
			return err
		}
	}
	if raw, ok := top["length_prefixed_packets"]; ok && !isNull(raw) {
		if c.LengthPrefixed, err = parseLengthPrefixed(raw); err != nil {
			return err
		}
	}
	if raw, ok := top["unparsed_tail"]; ok && !isNull(raw) {
		c.UnparsedTail, err = parseTail(raw)
	}
	return err
}

// parseTail gives the bytes of the "unparsed_tail" hex string. A 0x prefix is optional.
func parseTail(raw json.RawMessage) ([]byte, error) {
	text, err := pyStr(decodeAny(raw))
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	tail, err := pyFromHex(cutHexPrefix(text))
	if err != nil {
		return nil, fmt.Errorf("unparsed_tail is not a hex string: %s", pyRepr(firstRunes(text, 32)))
	}
	return tail, nil
}

// importPacket decodes the fields of packet id into c. It ignores an unknown id.
// r keeps the first field error.
func (c *Config) importPacket(id int64, r *fieldReader) {
	switch id {
	case PacketSystem:
		c.System = &SystemConfig{
			ICType:             num[uint16](r, "ic_type", "0"),
			CommunicationModes: num[uint8](r, "communication_modes", "0"),
			DeviceFlags:        num[uint8](r, "device_flags", "0"),
			PwrPin:             num[uint8](r, "pwr_pin", "0xff"),
			PwrPin2:            r.mask8("pwr_pin_2", "0xff"),
			PwrPin3:            r.mask8("pwr_pin_3", "0xff"),
		}
	case PacketManufacturer:
		c.Manufacturer = &ManufacturerData{
			ManufacturerID:           num[uint16](r, "manufacturer_id", "0"),
			BoardType:                num[uint8](r, "board_type", "0"),
			BoardRevision:            num[uint8](r, "board_revision", "0"),
			SimpleConfigDriverIndex:  num[uint16](r, "simple_config_driver_index", "0"),
			SimpleConfigDisplayIndex: num[uint16](r, "simple_config_display_index", "0"),
			SimpleConfigPowerIndex:   num[uint16](r, "simple_config_power_index", "0"),
			SimpleConfigConfiguredAt: r.bits("simple_config_configured_at", "0", 48),
		}
	case PacketPower:
		p := &PowerOption{PowerMode: num[uint8](r, "power_mode", "0")}
		mah := r.bits("battery_capacity_mah", "0", 24)
		p.BatteryCapacityMAh = [3]byte{byte(mah), byte(mah >> 8), byte(mah >> 16)}
		p.SleepTimeoutMs = num[uint16](r, "sleep_timeout_ms", "0")
		p.TxPower = num[uint8](r, "tx_power", "0")
		p.SleepFlags = num[uint8](r, "sleep_flags", "0")
		p.BatterySensePin = num[uint8](r, "battery_sense_pin", "0xff")
		p.BatterySenseEnablePin = num[uint8](r, "battery_sense_enable_pin", "0xff")
		p.BatterySenseFlags = num[uint8](r, "battery_sense_flags", "0")
		p.CapacityEstimator = num[uint8](r, "capacity_estimator", "0")
		p.VoltageScalingFactor = num[uint16](r, "voltage_scaling_factor", "0")
		p.DeepSleepCurrentUA = num[uint32](r, "deep_sleep_current_ua", "0")
		p.DeepSleepTimeSeconds = num[uint16](r, "deep_sleep_time_seconds", "0")
		p.ChargeEnablePin = num[uint8](r, "charge_enable_pin", "0xff")
		p.ChargeStatePin = num[uint8](r, "charge_state_pin", "0xff")
		p.ChargerFlags = num[uint8](r, "charger_flags", "0")
		p.MinWakeTimeSeconds = num[uint16](r, "min_wake_time_seconds", "0")
		p.ScreenTimeoutSeconds = num[uint8](r, "screen_timeout_seconds", "0")
		r.hexInto(p.Reserved[:], "reserved")
		c.Power = p
	case PacketDisplay:
		d := DisplayConfig{
			InstanceNumber:       num[uint8](r, "instance_number", "0"),
			DisplayTechnology:    num[uint8](r, "display_technology", "0"),
			PanelICType:          num[uint16](r, "panel_ic_type", "0"),
			PixelWidth:           num[uint16](r, "pixel_width", "0"),
			PixelHeight:          num[uint16](r, "pixel_height", "0"),
			ActiveWidthMm:        num[uint16](r, "active_width_mm", "0"),
			ActiveHeightMm:       num[uint16](r, "active_height_mm", "0"),
			TagType:              num[uint16](r, "legacy_tagtype", "0"),
			Rotation:             num[uint8](r, "rotation", "0"),
			ResetPin:             num[uint8](r, "reset_pin", "0xff"),
			BusyPin:              num[uint8](r, "busy_pin", "0xff"),
			DCPin:                num[uint8](r, "dc_pin", "0xff"),
			CSPin:                num[uint8](r, "cs_pin", "0xff"),
			DataPin:              num[uint8](r, "data_pin", "0xff"),
			PartialUpdateSupport: num[uint8](r, "partial_update_support", "0"),
			ColorScheme:          num[uint8](r, "color_scheme", "0"),
			TransmissionModes:    num[uint8](r, "transmission_modes", "0"),
			ClkPin:               num[uint8](r, "clk_pin", "0xff"),
		}
		for i := range d.ReservedPins {
			d.ReservedPins[i] = r.mask8(fmt.Sprintf("reserved_pin_%d", i+2), "0")
		}
		d.FullUpdateMC = num[uint16](r, "full_update_mC", "0")
		r.hexInto(d.Reserved[:], "reserved")
		c.Displays = append(c.Displays, d)
	case PacketLED:
		c.LEDs = append(c.LEDs, LedConfig{
			InstanceNumber: num[uint8](r, "instance_number", "0"),
			LedType:        num[uint8](r, "led_type", "0"),
			Led1R:          num[uint8](r, "led_1_r", "0"),
			Led2G:          num[uint8](r, "led_2_g", "0"),
			Led3B:          num[uint8](r, "led_3_b", "0"),
			Led4:           num[uint8](r, "led_4", "0"),
			LedFlags:       num[uint8](r, "led_flags", "0"),
		})
	case PacketSensor:
		c.Sensors = append(c.Sensors, SensorData{
			InstanceNumber:   num[uint8](r, "instance_number", "0"),
			SensorType:       num[uint16](r, "sensor_type", "0"),
			BusID:            num[uint8](r, "bus_id", "0"),
			I2CAddr7Bit:      r.mask8("i2c_addr_7bit", "0"),
			MSDDataStartByte: r.mask8("msd_data_start_byte", "0"),
		})
	case PacketDataBus:
		c.DataBuses = append(c.DataBuses, DataBus{
			InstanceNumber: num[uint8](r, "instance_number", "0"),
			BusType:        num[uint8](r, "bus_type", "0"),
			Pin1:           num[uint8](r, "pin_1", "0xff"),
			Pin2:           num[uint8](r, "pin_2", "0xff"),
			Pin3:           num[uint8](r, "pin_3", "0xff"),
			Pin4:           num[uint8](r, "pin_4", "0xff"),
			Pin5:           num[uint8](r, "pin_5", "0xff"),
			Pin6:           num[uint8](r, "pin_6", "0xff"),
			Pin7:           num[uint8](r, "pin_7", "0xff"),
			BusSpeedHz:     num[uint32](r, "bus_speed_hz", "0"),
			BusFlags:       num[uint8](r, "bus_flags", "0"),
			Pullups:        num[uint8](r, "pullups", "0"),
			Pulldowns:      num[uint8](r, "pulldowns", "0"),
		})
	case PacketBinaryInput:
		b := BinaryInputs{
			InstanceNumber: num[uint8](r, "instance_number", "0"),
			InputType:      num[uint8](r, "input_type", "0"),
			DisplayAs:      num[uint8](r, "display_as", "0"),
		}
		for i := range b.ReservedPins {
			b.ReservedPins[i] = r.mask8(fmt.Sprintf("reserved_pin_%d", i+1), "0")
		}
		b.InputFlags = num[uint8](r, "input_flags", "0")
		b.Invert = num[uint8](r, "invert", "0")
		b.Pullups = num[uint8](r, "pullups", "0")
		b.Pulldowns = num[uint8](r, "pulldowns", "0")
		b.ButtonDataByteIndex = r.mask8("button_data_byte_index", "0")
		b.PowerOffFlags = r.mask8("power_off_flags", "0")
		b.PowerOffHoldSec = r.mask8("power_off_hold_sec", "0")
		r.hexInto(b.Reserved[:], "reserved")
		c.BinaryInputs = append(c.BinaryInputs, b)
	case PacketWifi:
		w := &WifiConfig{}
		r.cString(w.SSID[:], "ssid")
		r.cString(w.Password[:], "password")
		w.EncryptionType = r.mask8("encryption_type", "0")
		r.cString(w.ServerURL[:], "server_url")
		w.ServerPort = num[uint16](r, "server_port", "2446")
		c.Wifi = w
	case PacketSecurity:
		s := &SecurityConfig{}
		copy(s.EncryptionKey[:], r.key())
		s.EncryptionEnabled = r.mask8("encryption_enabled", "0")
		s.SessionTimeoutSeconds = uint16(r.bits("session_timeout_seconds", "0", 16))
		s.Flags = r.mask8("flags", "0")
		s.ResetPin = r.mask8("reset_pin", "0xff")
		c.Security = s
	case PacketTouch:
		c.TouchControllers = append(c.TouchControllers, TouchController{
			InstanceNumber:     num[uint8](r, "instance_number", "0"),
			TouchICType:        num[uint16](r, "touch_ic_type", "0"),
			BusID:              num[uint8](r, "bus_id", "0xff"),
			I2CAddr7Bit:        num[uint8](r, "i2c_addr_7bit", "0"),
			IntPin:             num[uint8](r, "int_pin", "0xff"),
			RstPin:             num[uint8](r, "rst_pin", "0xff"),
			DisplayInstance:    num[uint8](r, "display_instance", "0"),
			Flags:              num[uint8](r, "flags", "0"),
			PollIntervalMs:     num[uint8](r, "poll_interval_ms", "0"),
			TouchDataStartByte: r.mask8("touch_data_start_byte", "0"),
		})
	case PacketPassiveBuzzer:
		c.Buzzers = append(c.Buzzers, PassiveBuzzer{
			InstanceNumber: num[uint8](r, "instance_number", "0"),
			DrivePin:       num[uint8](r, "drive_pin", "0"),
			EnablePin:      num[uint8](r, "enable_pin", "0xff"),
			Flags:          num[uint8](r, "flags", "0"),
			DutyPercent:    num[uint8](r, "duty_percent", "0"),
		})
	case PacketNFC:
		c.NFC = append(c.NFC, NfcConfig{
			InstanceNumber:        num[uint8](r, "instance_number", "0"),
			NfcICType:             num[uint8](r, "nfc_ic_type", "0"),
			BusInstance:           num[uint8](r, "bus_instance", "0"),
			Flags:                 num[uint8](r, "flags", "0"),
			FieldDetectPin:        num[uint8](r, "field_detect_pin", "0xff"),
			FieldDetectMode:       num[uint8](r, "field_detect_mode", "0"),
			FieldDetectActive:     num[uint8](r, "field_detect_active", "0"),
			FieldDetectDebounceMs: num[uint8](r, "field_detect_debounce_ms", "0"),
			PowerPin:              num[uint8](r, "power_pin", "0xff"),
			PowerActive:           num[uint8](r, "power_active", "0"),
			PowerOnDelayMs:        num[uint8](r, "power_on_delay_ms", "0"),
			PowerOffDelayMs:       num[uint8](r, "power_off_delay_ms", "0"),
			AdvButtonByteIndex:    num[uint8](r, "adv_button_byte_index", "0"),
			AdvButtonButtonID:     num[uint8](r, "adv_button_button_id", "0"),
			ReservedPin1:          num[uint8](r, "reserved_pin_1", "0"),
			ReservedPin2:          num[uint8](r, "reserved_pin_2", "0"),
		})
	case PacketFlash:
		c.Flash = append(c.Flash, FlashConfig{
			InstanceNumber:  num[uint8](r, "instance_number", "0"),
			FlashICType:     num[uint8](r, "flash_ic_type", "0"),
			BusInstance:     num[uint8](r, "bus_instance", "0"),
			Flags:           num[uint8](r, "flags", "0"),
			MOSIPin:         num[uint8](r, "mosi_pin", "0xff"),
			SCKPin:          num[uint8](r, "sck_pin", "0xff"),
			CSPin:           num[uint8](r, "cs_pin", "0xff"),
			PowerPin:        num[uint8](r, "power_pin", "0xff"),
			PowerActive:     num[uint8](r, "power_active", "0"),
			PowerOnDelayMs:  num[uint8](r, "power_on_delay_ms", "0"),
			PowerOffDelayMs: num[uint8](r, "power_off_delay_ms", "0"),
			Mode:            num[uint8](r, "mode", "0"),
		})
	case PacketDataExtended:
		e := &DataExtended{}
		for _, f := range []struct {
			dst []byte
			key string
		}{
			{e.ManufacturerName[:], "manufacturer_name"}, {e.ModelName[:], "model_name"},
			{e.SerialNumber[:], "serial_number"}, {e.FriendlyName[:], "friendly_name"},
			{e.DeviceLocation[:], "device_location"}, {e.DeviceID[:], "device_id"},
			{e.CustomString1[:], "custom_string_1"}, {e.CustomString2[:], "custom_string_2"},
			{e.CustomString3[:], "custom_string_3"},
		} {
			r.cString(f.dst, f.key)
		}
		c.DataExtended = e
	}
}

type fieldReader struct {
	f   map[string]any
	err error
}

// get gives the field key, or the string def when it is absent.
func (r *fieldReader) get(key, def string) any {
	if v, ok := r.f[key]; ok {
		return v
	}
	return def
}

// fail records the error of the field key. Only the first error stays.
func (r *fieldReader) fail(key string, err error) {
	if r.err == nil {
		r.err = fmt.Errorf("field %s: %w", key, err)
	}
}

// cString copies the string field key into dst, NUL-padded. It fails when the string is longer than dst.
func (r *fieldReader) cString(dst []byte, key string) {
	s := r.str(key)
	if len(s) > len(dst) {
		r.fail(key, fmt.Errorf("%d bytes, at most %d", len(s), len(dst)))
	}
	clear(dst)
	copy(dst, s)
}

// int gives the field key as Python int() does, or def when it is absent.
func (r *fieldReader) int(key, def string) int64 {
	v, err := pyInt(r.get(key, def))
	if err != nil {
		r.fail(key, err)
	}
	return v
}

// bits gives the field key, or 0 and an error when it does not fit in n bits.
func (r *fieldReader) bits(key, def string, n uint) uint64 {
	v := r.int(key, def)
	if v < 0 || uint64(v) >= 1<<n {
		r.fail(key, fmt.Errorf("value %d does not fit in %d bits", v, n))
		return 0
	}
	return uint64(v)
}

// num gives the field key as a T, or 0 and an error when it is out of range.
func num[T uint8 | uint16 | uint32](r *fieldReader, key, def string) T {
	var max T
	max--
	v := r.int(key, def)
	if v < 0 || uint64(v) > uint64(max) {
		r.fail(key, fmt.Errorf("value %d out of range 0..%d", v, max))
		return 0
	}
	return T(v)
}

// mask8 gives the low 8 bits of the field key, with no range check.
func (r *fieldReader) mask8(key, def string) uint8 { return uint8(r.int(key, def)) }

// str gives the field key as Python str() does, or "" when it is absent.
func (r *fieldReader) str(key string) string {
	s, err := pyStr(r.get(key, ""))
	if err != nil {
		r.fail(key, err)
	}
	return s
}

// hexInto copies the hex string of the field key into dst. An odd count of
// digits gets a leading 0.
func (r *fieldReader) hexInto(dst []byte, key string) {
	text, err := pyStr(r.get(key, "0x0"))
	if err != nil {
		r.fail(key, err)
		return
	}
	text = cutHexPrefix(strings.TrimSpace(text))
	if utf8.RuneCountInString(text)%2 == 1 {
		text = "0" + text
	}
	raw, err := pyFromHex(text)
	if err != nil {
		if r.err == nil {
			r.err = err
		}
		return
	}
	copy(dst, raw)
}

// key gives the 16-byte encryption key, or nil when the value is empty, null,
// false or 0. Another value is an error.
func (r *fieldReader) key() []byte {
	switch v := r.get("encryption_key", "").(type) {
	case string:
		b, err := pyFromHex(v)
		switch {
		case v == "":
			return nil
		case err != nil:
			r.fail("encryption_key", err)
		case len(b) != 16:
			r.fail("encryption_key", fmt.Errorf("key has %d bytes, want 16", len(b)))
		default:
			return b
		}
		return nil
	case nil:
		return nil
	case bool:
		if !v {
			return nil
		}
	case json.Number:
		if f, err := v.Float64(); err == nil && f == 0 {
			return nil
		}
	}
	r.fail("encryption_key", errors.New("value is not a hex string"))
	return nil
}

// decodeAny decodes raw with json.Number for numbers, or gives nil on an error.
func decodeAny(raw json.RawMessage) any {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	_ = d.Decode(&v)
	return v
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// pyInt converts v as Python int() does: a JSON integer, a bool, or a decimal or
// 0x hex string.
func pyInt(v any) (int64, error) {
	switch v := v.(type) {
	case json.Number:
		return strconv.ParseInt(string(v), 10, 64)
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		s := strings.TrimSpace(v)
		if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
			u, err := strconv.ParseUint(s[2:], 16, 63)
			return int64(u), err
		}
		return strconv.ParseInt(s, 10, 64)
	}
	return 0, fmt.Errorf("not an integer: %s", pyReprValue(v))
}

// pyIntID reads a packet id: an integer, a number cut to an integer, or a
// decimal string. A missing id is an error.
func pyIntID(v any) (int64, error) {
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
		f, err := n.Float64()
		return int64(f), err
	}
	if s, ok := v.(string); ok {
		return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	if v == nil {
		return 0, errors.New("packet has no id")
	}
	return pyInt(v)
}

// pyStr converts v as Python str() does for a string, an integer, a bool or None.
func pyStr(v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case json.Number:
		if s := string(v); !strings.ContainsAny(s, ".eE") {
			if s == "-0" {
				return "0", nil
			}
			return s, nil
		}
	case bool:
		if v {
			return "True", nil
		}
		return "False", nil
	case nil:
		return "None", nil
	}
	return "", fmt.Errorf("unsupported value %s", pyReprValue(v))
}

func cutHexPrefix(s string) string {
	if len(s) >= 2 && strings.EqualFold(s[:2], "0x") {
		return s[2:]
	}
	return s
}

// pyFromHex decodes s as Python bytes.fromhex does. The error gives the position
// of the first bad rune.
func pyFromHex(s string) ([]byte, error) {
	// Step 1: reject any rune that is not ASCII.
	rs := []rune(s)
	bad := func(i int) error {
		return fmt.Errorf("non-hexadecimal number found in fromhex() arg at position %d", i)
	}
	for i, r := range rs {
		if r > 0x7f {
			return nil, bad(i)
		}
	}
	// Step 2: define the hex digit reader.
	nib := func(i int) (byte, bool) {
		if i >= len(rs) {
			return 0, false
		}
		r := rs[i]
		switch {
		case r >= '0' && r <= '9':
			return byte(r - '0'), true
		case r >= 'a' && r <= 'f':
			return byte(r - 'a' + 10), true
		case r >= 'A' && r <= 'F':
			return byte(r - 'A' + 10), true
		}
		return 0, false
	}
	// Step 3: join digit pairs and skip white space.
	var out []byte
	for i := 0; i < len(rs); {
		if strings.ContainsRune(" \t\n\r\v\f", rs[i]) {
			i++
			continue
		}
		hi, ok := nib(i)
		if !ok {
			return nil, bad(i)
		}
		lo, ok := nib(i + 1)
		if !ok {
			return nil, bad(i + 1)
		}
		out = append(out, hi<<4|lo)
		i += 2
	}
	return out, nil
}

// parseFindMyRaw decodes "findmy_config_raw": whole 130-byte FindMy packets in
// hex.
func parseFindMyRaw(v any) ([]byte, error) {
	s, err := pyStr(v)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(s, "0x")
	raw, err := pyFromHex(text)
	if err != nil {
		return nil, fmt.Errorf("findmy_config_raw is not a hex string: %s", pyRepr(firstRunes(text, 32)))
	}
	bad := len(raw) == 0 || len(raw)%FindMyPacketSize != 0
	for i := 0; !bad && i < len(raw); i += FindMyPacketSize {
		bad = raw[i+1] != PacketFindMy
	}
	if bad {
		return nil, errors.New("findmy_config_raw must be whole 130-byte FindMy packets ([number][0x2d][128 bytes])")
	}
	return raw, nil
}

// parseLengthPrefixed decodes "length_prefixed_packets". Each entry needs a type
// of 0x80 to 0xFF and a number of 0 to 255.
func parseLengthPrefixed(raw json.RawMessage) ([]LengthPrefixedPacket, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, errors.New("length_prefixed_packets is not a list")
	}
	var out []LengthPrefixedPacket
	for _, e := range entries {
		typ, number, body, err := lpEntry(decodeAny(e))
		if err != nil {
			return nil, fmt.Errorf("length_prefixed_packets entry is malformed: %s", reprJSON(e))
		}
		outOfRange := typ < LengthPrefixedMinType || typ > 0xFF || number < 0 || number > 0xFF
		if outOfRange {
			return nil, fmt.Errorf("length_prefixed_packets entry is out of range: id %d, number %d", typ, number)
		}
		out = append(out, LengthPrefixedPacket{uint8(number), uint8(typ), body})
	}
	return out, nil
}

// lpEntry gives the type, number and body of one "length_prefixed_packets" entry.
func lpEntry(v any) (typ, number int64, body []byte, err error) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, 0, nil, errors.New("not an object")
	}
	idV, ok1 := m["id"]
	numV, ok2 := m["number"]
	bodyV, ok3 := m["body"]
	missingKey := !ok1 || !ok2 || !ok3
	if missingKey {
		return 0, 0, nil, errors.New("missing key")
	}
	if typ, err = pyInt(idV); err != nil {
		return
	}
	if number, err = pyInt(numV); err != nil {
		return
	}
	text, err := pyStr(bodyV)
	if err != nil {
		return
	}
	body, err = pyFromHex(cutHexPrefix(strings.TrimSpace(text)))
	return
}

func firstRunes(s string, n int) string {
	rs := []rune(s)
	return string(rs[:min(n, len(rs))])
}

// pyRepr gives s as Python repr() does.
func pyRepr(s string) string {
	// Step 1: select the quote as Python does.
	q := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		q = '"'
	}
	// Step 2: write each rune, escaped as needed.
	var b strings.Builder
	b.WriteRune(q)
	for _, r := range s {
		switch {
		case r == q || r == '\\':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x7f && r >= 0x20, r > 0x7f && unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteRune(q)
	return b.String()
}

// pyReprValue gives v like Python repr(), but map keys come out sorted and a
// number keeps its JSON text.
func pyReprValue(v any) string {
	b, _ := json.Marshal(v)
	return reprJSON(b)
}

// reprJSON gives the JSON value raw like Python repr() of the decoded value,
// but a number keeps its JSON text.
func reprJSON(raw []byte) string {
	// Step 1: read the JSON tokens in order.
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var b strings.Builder
	// Step 2: write one value, with its children.
	var walk func() bool
	walk = func() bool {
		t, err := d.Token()
		if err != nil {
			return false
		}
		switch t := t.(type) {
		case json.Delim:
			open, end := "[", ']'
			if t == '{' {
				open, end = "{", '}'
			}
			b.WriteString(open)
			for i := 0; d.More(); i++ {
				if i > 0 {
					b.WriteString(", ")
				}
				if end == '}' {
					k, _ := d.Token()
					b.WriteString(pyRepr(fmt.Sprint(k)) + ": ")
				}
				if !walk() {
					return false
				}
			}
			_, _ = d.Token()
			b.WriteRune(end)
		case string:
			b.WriteString(pyRepr(t))
		case json.Number:
			b.WriteString(t.String())
		case bool:
			b.WriteString(map[bool]string{true: "True", false: "False"}[t])
		case nil:
			b.WriteString("None")
		}
		return true
	}
	// Step 3: write the top value.
	walk()
	return b.String()
}
