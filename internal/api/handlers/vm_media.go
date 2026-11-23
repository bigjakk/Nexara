package handlers

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/bigjakk/nexara/internal/proxmox"
	"github.com/bigjakk/nexara/internal/pvefield"
)

// mediaDriveKey is a key a QEMU CD/DVD drive can sit on.
var mediaDriveKey = regexp.MustCompile(`^(?:ide[0-3]|sata[0-5]|scsi(?:30|[12]?\d))$`)

// cdromDrives lists the config's CD/DVD drives, cloud-init drives excluded,
// sorted by key.
func cdromDrives(config proxmox.VMConfig) []string {
	var keys []string
	for key, raw := range config {
		value, ok := raw.(string)
		if !ok || !mediaDriveKey.MatchString(key) {
			continue
		}
		props, ok := pvefield.ParsePropertyString(value, "file")
		if !ok || props["media"] != "cdrom" || cloudInitVolumeRe.MatchString(driveFile(props)) {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// driveFile is a drive's volume: file, or its alias volume (Drive.pm).
func driveFile(props map[string]string) string {
	if f, ok := props["file"]; ok {
		return f
	}
	return props["volume"]
}

// mediaTarget picks the drive a mount or eject writes and the value to write:
// only a real CD/DVD drive, never the cloud-init drive (also media=cdrom,
// and Proxmox frees its volume when it is replaced) or a disk. An empty key
// with no error means there is nothing to write (eject with no CD drive).
func mediaTarget(config proxmox.VMConfig, device, volid string) (key, value string, err error) {
	drives := cdromDrives(config)
	switch {
	case device != "":
		if !mediaDriveKey.MatchString(device) {
			return "", "", fiber.NewError(fiber.StatusBadRequest, device+" is not a drive slot")
		}
		if _, taken := config[device]; taken && !slices.Contains(drives, device) {
			return "", "", fiber.NewError(fiber.StatusConflict,
				device+" is not a CD/DVD drive (it is a disk or the cloud-init drive); pick a CD/DVD drive")
		}
		key = device
	case len(drives) == 1:
		key = drives[0]
	case len(drives) > 1:
		return "", "", fiber.NewError(fiber.StatusConflict,
			"the VM has several CD/DVD drives ("+strings.Join(drives, ", ")+"); name one with device")
	default:
		if volid == "none" {
			return "", "", nil
		}
		if _, taken := config["ide2"]; taken {
			return "", "", fiber.NewError(fiber.StatusConflict,
				"the VM has no CD/DVD drive and ide2 is in use; add a CD/DVD drive on the Hardware tab")
		}
		key = "ide2"
	}

	current, _ := config[key].(string)
	if current == "" {
		if volid == "none" {
			return "", "", nil // nothing to eject from a slot that holds nothing
		}
		return key, volid + ",media=cdrom", nil
	}
	// Replace only the volume, keeping the drive's other options, as the
	// Hardware tab's buildCDROM does.
	parts := strings.Split(current, ",")
	for i, part := range parts {
		if k, _, _ := strings.Cut(part, "="); k == "file" || k == "volume" {
			parts[i] = k + "=" + volid
			return key, strings.Join(parts, ","), nil
		}
	}
	if strings.Contains(parts[0], "=") {
		parts = append([]string{volid}, parts...)
	} else {
		parts[0] = volid
	}
	return key, strings.Join(parts, ","), nil
}
