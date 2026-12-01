package paymentprovider

import "strings"

// MaskVPA partially hides a UPI VPA. Example: "john@okhdfc" -> "jo**@okhdfc"
func MaskVPA(vpa string) string {
	parts := strings.SplitN(vpa, "@", 2)
	if len(parts) != 2 {
		return vpa
	}
	local := parts[0]
	if len(local) <= 2 {
		return vpa
	}
	return local[:2] + strings.Repeat("*", len(local)-2) + "@" + parts[1]
}
