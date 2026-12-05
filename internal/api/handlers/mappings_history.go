package handlers

// MappingsHistory is the Resource Mappings tab's kind: the cluster's USB, PCI
// and directory mappings, told apart by type.
func MappingsHistory() HistoryKind {
	return HistoryKind{
		Name:       "mappings",
		Categories: []string{"usb", "pci", "dir", "other"},
		Default:    "other",
		Rules: []HistoryRule{
			typeRule("usb", "usb_mapping"),
			typeRule("pci", "pci_mapping"),
			typeRule("dir", "dir_mapping"),
		},
		Select:        SelectTypes("usb_mapping", "pci_mapping", "dir_mapping"),
		ObjectTypes:   []string{"usb_mapping", "pci_mapping", "dir_mapping"},
		ObservedTypes: observedOf("usb_mapping", "pci_mapping", "dir_mapping"),
	}
}

// USBMappingHistory is one USB mapping's kind.
func USBMappingHistory() HistoryKind {
	return objectHistory("usb-mapping", "mapping_id", []string{"usb_mapping"}, "usb_mapping")
}

// PCIMappingHistory is one PCI mapping's kind.
func PCIMappingHistory() HistoryKind {
	return objectHistory("pci-mapping", "mapping_id", []string{"pci_mapping"}, "pci_mapping")
}

// DirMappingHistory is one directory mapping's kind.
func DirMappingHistory() HistoryKind {
	return objectHistory("dir-mapping", "mapping_id", []string{"dir_mapping"}, "dir_mapping")
}
