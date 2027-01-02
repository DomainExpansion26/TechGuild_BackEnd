package service

import "testing"

func TestValidateIndividualIDNumber(t *testing.T) {
	tests := []struct {
		name    string
		docType string
		id      string
		wantErr bool
	}{
		{name: "aadhaar valid", docType: "AADHAAR", id: "234567890123"},
		{name: "aadhaar letters", docType: "AADHAAR", id: "23456789012A", wantErr: true},
		{name: "aadhaar short", docType: "AADHAAR", id: "23456789012", wantErr: true},
		{name: "pan valid", docType: "PAN", id: "ABCDE1234F"},
		{name: "pan lowercase already normalized by caller", docType: "PAN", id: "ABCDE1234F"},
		{name: "pan wrong shape", docType: "PAN", id: "ABCD12345F", wantErr: true},
		{name: "passport valid", docType: "PASSPORT", id: "A1234567"},
		{name: "passport short", docType: "PASSPORT", id: "A123456", wantErr: true},
		{name: "driving license valid", docType: "DRIVING_LICENSE", id: "MH0120190012345"},
		{name: "driving license with hyphen", docType: "DRIVING_LICENSE", id: "MH-012019001234"},
		{name: "driving license short", docType: "DRIVING_LICENSE", id: "MH012019", wantErr: true},
		{name: "unknown doc type", docType: "VOTER_ID", id: "ABC1234567", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateIndividualIDNumber(tc.docType, tc.id)
			if tc.wantErr && err == nil {
				t.Fatalf("validateIndividualIDNumber(%q, %q) = nil, want error", tc.docType, tc.id)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateIndividualIDNumber(%q, %q) = %v, want nil", tc.docType, tc.id, err)
			}
		})
	}
}
