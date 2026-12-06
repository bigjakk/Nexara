package proxmox

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Custom CPU models, /cluster/qemu/custom-cpu-models (pve-manager
// API2/Cluster/Qemu/CustomCPUModels.pm, CapCustomCPUModels): the section config
// virtual-guest/cpu-models.conf, cluster-wide. The properties are qemu-server's
// $cpu_fmt (PVE/QemuServer/CPUConfig.pm).

const (
	customCPUPrefix = "custom-"
	// cputypeMax is the maxLength of cputype in Proxmox's schema, held here to
	// the name without its prefix, which is what a create is typed with.
	cputypeMax = 40
)

var (
	// cpuFlagsRe is $cpu_flag_any_re joined by ";": a custom model may name any
	// flag QEMU knows, unlike a VM's own flags.
	cpuFlagsRe = regexp.MustCompile(`^[+-][a-zA-Z0-9\-_.]+(;[+-][a-zA-Z0-9\-_.]+)*$`)
	// reportedModelRe is a QEMU CPU model name's alphabet. The list is the node's
	// (pve-qemu-kvm's cpu-models JSON, which a QEMU update extends), so only the
	// shape is held and Proxmox answers for a name it does not know.
	reportedModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	// hvVendorIDRe is the hv-vendor-id pattern.
	hvVendorIDRe = regexp.MustCompile(`^[a-zA-Z0-9]{1,12}$`)
	// physBitsRe is parse_phys_bits: host or one or two digits, 8 to 64.
	physBitsRe = regexp.MustCompile(`^(host|\d{1,2})$`)
	// cpuModelKeys are the properties a custom model can lose through delete:
	// every one but cputype and reported-model, which Proxmox refuses.
	cpuModelKeys = []string{"hidden", "hv-vendor-id", "flags", "guest-phys-bits", "phys-bits", "level"}
)

// CustomCPUModel is one entry of GET /cluster/qemu/custom-cpu-models. Only the
// properties the model sets are present; Digest is the whole file's.
type CustomCPUModel struct {
	CPUType       string      `json:"cputype"`
	ReportedModel string      `json:"reported-model"`
	Hidden        *FlexBool   `json:"hidden"`
	HVVendorID    string      `json:"hv-vendor-id"`
	Flags         string      `json:"flags"`
	GuestPhysBits *FlexInt    `json:"guest-phys-bits"`
	PhysBits      *FlexString `json:"phys-bits"`
	Level         *FlexInt    `json:"level"`
	Digest        string      `json:"digest"`
}

// CustomCPUModelParams holds the properties of a create or an update. A nil
// field is not sent.
type CustomCPUModelParams struct {
	ReportedModel *string
	Hidden        *bool
	HVVendorID    *string
	Flags         *string
	GuestPhysBits *int
	PhysBits      *string
	Level         *int64
}

// UpdateCustomCPUModelParams is an update: the changed properties, the ones to
// remove, and the listing's digest.
type UpdateCustomCPUModelParams struct {
	CustomCPUModelParams
	// Delete names properties to remove (cpuModelKeys); none is also set.
	Delete []string
	Digest string
}

// CustomCPUModelName strips ONE leading "custom-" as Proxmox does
// (s/^custom-//) and checks the rest as pve-configid, at most cputypeMax long.
// The prefix is optional on every route, so a name with and without it address
// the same model; a model whose own name starts with custom- keeps that part.
func CustomCPUModelName(cputype string) (string, error) {
	name := strings.TrimPrefix(cputype, customCPUPrefix)
	if len(name) > cputypeMax {
		return "", fmt.Errorf("%w: CPU model name is longer than %d characters", ErrInvalidInput, cputypeMax)
	}
	if err := validateMappingID(name); err != nil {
		return "", fmt.Errorf("%w: CPU model name %q must start with a letter and hold only letters, digits, '_' and '-' (2 characters or more, after an optional custom- prefix)", ErrInvalidInput, cputype)
	}
	return name, nil
}

// cpuModelWire is the name as sent, for Proxmox to strip once more: a name that
// itself starts with custom- keeps the prefix so that one strip leaves it whole.
func cpuModelWire(name string) string {
	if strings.HasPrefix(name, customCPUPrefix) {
		return customCPUPrefix + name
	}
	return name
}

// validate applies $cpu_fmt's own limits to the properties that are set.
func (p CustomCPUModelParams) validate() error {
	if p.ReportedModel != nil && !reportedModelRe.MatchString(*p.ReportedModel) {
		return fmt.Errorf("%w: reported-model %q is not a CPU model name", ErrInvalidInput, *p.ReportedModel)
	}
	if p.HVVendorID != nil && !hvVendorIDRe.MatchString(*p.HVVendorID) {
		return fmt.Errorf("%w: hv-vendor-id must be 1 to 12 letters or digits", ErrInvalidInput)
	}
	if p.Flags != nil && !cpuFlagsRe.MatchString(*p.Flags) {
		return fmt.Errorf("%w: flags must be +FLAG or -FLAG entries separated by ';'", ErrInvalidInput)
	}
	if p.GuestPhysBits != nil && (*p.GuestPhysBits < 32 || *p.GuestPhysBits > 64) {
		return fmt.Errorf("%w: guest-phys-bits must be between 32 and 64", ErrInvalidInput)
	}
	if p.PhysBits != nil {
		bits, err := strconv.Atoi(*p.PhysBits)
		if !physBitsRe.MatchString(*p.PhysBits) || (*p.PhysBits != "host" && (err != nil || bits < 8 || bits > 64)) {
			return fmt.Errorf("%w: phys-bits must be an integer between 8 and 64 or host", ErrInvalidInput)
		}
	}
	if p.Level != nil && (*p.Level < 0 || *p.Level > 4294967295) {
		return fmt.Errorf("%w: level must be between 0 and 4294967295", ErrInvalidInput)
	}
	return nil
}

// set writes the properties that are set into form.
func (p CustomCPUModelParams) set(form url.Values) {
	if p.ReportedModel != nil {
		form.Set("reported-model", *p.ReportedModel)
	}
	if p.Hidden != nil {
		form.Set("hidden", boolForm(*p.Hidden))
	}
	if p.HVVendorID != nil {
		form.Set("hv-vendor-id", *p.HVVendorID)
	}
	if p.Flags != nil {
		form.Set("flags", *p.Flags)
	}
	if p.GuestPhysBits != nil {
		form.Set("guest-phys-bits", strconv.Itoa(*p.GuestPhysBits))
	}
	if p.PhysBits != nil {
		form.Set("phys-bits", *p.PhysBits)
	}
	if p.Level != nil {
		form.Set("level", strconv.FormatInt(*p.Level, 10))
	}
}

func boolForm(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// isSet reports whether the delete key is also sent as a value.
func (p CustomCPUModelParams) isSet(key string) bool {
	switch key {
	case "hidden":
		return p.Hidden != nil
	case "hv-vendor-id":
		return p.HVVendorID != nil
	case "flags":
		return p.Flags != nil
	case "guest-phys-bits":
		return p.GuestPhysBits != nil
	case "phys-bits":
		return p.PhysBits != nil
	case "level":
		return p.Level != nil
	}
	return false
}

// ValidateCustomCPUModelUpdate checks an update before anything is sent: the
// values, the delete list (only properties a model can lose; Proxmox refuses
// cputype and reported-model) and that no key is both sent and deleted, which
// Proxmox would resolve by dropping the value.
func ValidateCustomCPUModelUpdate(p UpdateCustomCPUModelParams) error {
	if err := p.validate(); err != nil {
		return err
	}
	for _, k := range p.Delete {
		if !slices.Contains(cpuModelKeys, k) {
			return fmt.Errorf("%w: %q cannot be deleted from a custom CPU model", ErrInvalidInput, k)
		}
		if p.isSet(k) {
			return fmt.Errorf("%w: %s is both set and deleted", ErrInvalidInput, k)
		}
	}
	if p.Digest == "" || p.Digest == "0" {
		return fmt.Errorf("%w: a custom CPU model update needs the digest of the listing it is based on", ErrInvalidInput)
	}
	if len(p.Digest) > mappingDigestMax {
		return fmt.Errorf("%w: digest is longer than %d characters", ErrInvalidInput, mappingDigestMax)
	}
	return nil
}

// ListCustomCPUModels reads GET /cluster/qemu/custom-cpu-models: the models the
// token holds a Mapping privilege on. An absent list is an empty one.
func (c *Client) ListCustomCPUModels(ctx context.Context) ([]CustomCPUModel, error) {
	var models []CustomCPUModel
	if err := c.do(ctx, "/cluster/qemu/custom-cpu-models", &models); err != nil {
		return nil, fmt.Errorf("list custom CPU models: %w", err)
	}
	if models == nil {
		models = []CustomCPUModel{}
	}
	return models, nil
}

// CreateCustomCPUModel creates a model. reported-model is required, as in
// Proxmox's create.
func (c *Client) CreateCustomCPUModel(ctx context.Context, cputype string, params CustomCPUModelParams) error {
	name, err := CustomCPUModelName(cputype)
	if err != nil {
		return err
	}
	if params.ReportedModel == nil {
		return fmt.Errorf("%w: reported-model is required", ErrInvalidInput)
	}
	if err := params.validate(); err != nil {
		return err
	}
	form := url.Values{}
	form.Set("cputype", cpuModelWire(name))
	params.set(form)
	if err := c.doPost(ctx, "/cluster/qemu/custom-cpu-models", form, nil); err != nil {
		return fmt.Errorf("create custom CPU model %s: %w", name, err)
	}
	return nil
}

// UpdateCustomCPUModel writes only the properties that are set and removes the
// ones in Delete (one comma list), under the listing's digest.
func (c *Client) UpdateCustomCPUModel(ctx context.Context, cputype string, params UpdateCustomCPUModelParams) error {
	name, err := CustomCPUModelName(cputype)
	if err != nil {
		return err
	}
	if err := ValidateCustomCPUModelUpdate(params); err != nil {
		return err
	}
	form := url.Values{}
	params.set(form)
	if len(params.Delete) > 0 {
		form.Set("delete", strings.Join(params.Delete, ","))
	}
	form.Set("digest", params.Digest)
	if err := c.doPut(ctx, "/cluster/qemu/custom-cpu-models/"+url.PathEscape(cpuModelWire(name)), form, nil); err != nil {
		return fmt.Errorf("update custom CPU model %s: %w", name, err)
	}
	return nil
}

// DeleteCustomCPUModel removes a model; Proxmox refuses a missing one and
// checks no VM that uses it.
func (c *Client) DeleteCustomCPUModel(ctx context.Context, cputype string) error {
	name, err := CustomCPUModelName(cputype)
	if err != nil {
		return err
	}
	if err := c.doDelete(ctx, "/cluster/qemu/custom-cpu-models/"+url.PathEscape(cpuModelWire(name)), nil); err != nil {
		return fmt.Errorf("delete custom CPU model %s: %w", name, err)
	}
	return nil
}

// GetClusterCPUFlags reads GET /cluster/qemu/cpu-flags: every flag QEMU
// understands, the set a custom model may name, with the nodes each is usable
// on. arch and accel are sent only when set.
func (c *Client) GetClusterCPUFlags(ctx context.Context, arch, accel string) ([]CPUFlag, error) {
	q := url.Values{}
	if arch != "" {
		q.Set("arch", arch)
	}
	if accel != "" {
		q.Set("accel", accel)
	}
	path := "/cluster/qemu/cpu-flags"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var flags []CPUFlag
	if err := c.do(ctx, path, &flags); err != nil {
		return nil, fmt.Errorf("get cluster CPU flags: %w", err)
	}
	return flags, nil
}
