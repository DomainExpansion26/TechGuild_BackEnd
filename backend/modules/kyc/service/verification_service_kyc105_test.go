package service

import (
	"errors"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/google/uuid"

	"techguild-backend/models"
	kycrepo "techguild-backend/modules/kyc/repository"
)

// KYC-105: UploadDocument must persist the Cloudinary public id (needed to
// delete the asset later), and re-upload must destroy the old asset with a
// valid resource type ("image"), falling back to the URL when public_id is
// empty. "auto" is not a valid Cloudinary destroy type and was a silent no-op.

type mockKYC105Repo struct {
	kycrepo.VerificationRecordsRepository

	record         *models.VerificationRecord
	existingDocs   []models.VerificationDocument
	created        *models.VerificationDocument
	deletedDocType string
	replaceErr     error
}

func (m *mockKYC105Repo) GetActiveVerificationByUser(string) (*models.VerificationRecord, error) {
	return m.record, nil
}

func (m *mockKYC105Repo) GetDocuments(string) ([]models.VerificationDocument, error) {
	return m.existingDocs, nil
}

func (m *mockKYC105Repo) ReplaceDocument(doc *models.VerificationDocument, deleteDocTypes []string, selectedBusinessDoc string) error {
	m.created = doc
	m.deletedDocType = strings.Join(deleteDocTypes, ",")
	return m.replaceErr
}

func (m *mockKYC105Repo) UpdateVerificationRecord(*models.VerificationRecord) error { return nil }

// uploadStub returns a seam implementation returning fixed url/publicID/mime.
func uploadStub(url, publicID string) func(multipart.File, string) (string, string, string, error) {
	return func(multipart.File, string) (string, string, string, error) {
		return url, publicID, "image/jpeg", nil
	}
}

// deleteCall records one DeleteFromCloudinary invocation.
type deleteCall struct {
	publicID     string
	resourceType string
}

func stubKYC105Delete(t *testing.T) *[]deleteCall {
	t.Helper()

	var calls []deleteCall
	previous := cloudinaryDeleteFunc
	cloudinaryDeleteFunc = func(publicID string, resourceType string) error {
		calls = append(calls, deleteCall{publicID: publicID, resourceType: resourceType})
		return nil
	}
	t.Cleanup(func() { cloudinaryDeleteFunc = previous })

	return &calls
}

func draftKYC105Record() *models.VerificationRecord {
	return &models.VerificationRecord{
		ID:     uuid.New(),
		UserID: uuid.New(),
		Type:   models.VerificationIndividual,
		Status: models.VerificationDraft,
	}
}

func TestUploadDocument_KYC105_PopulatesPublicID(t *testing.T) {
	record := draftKYC105Record()
	repo := &mockKYC105Repo{record: record}
	svc := &VerificationService{verificationRecordsRepo: repo}
	deleteCalls := stubKYC105Delete(t)

	const (
		wantURL      = "https://res.cloudinary.com/demo/image/upload/v1/verification_documents/aadhaar-abc.jpg"
		wantPublicID = "verification_documents/aadhaar-abc"
	)
	svc.uploadDocumentFn = uploadStub(wantURL, wantPublicID)

	resp, err := svc.UploadDocument(record.UserID.String(), models.DocTypeAadhaar, nil, "aadhaar.jpg")
	if err != nil {
		t.Fatalf("UploadDocument returned an error: %v", err)
	}

	if repo.created == nil {
		t.Fatal("ReplaceDocument was never called")
	}
	if repo.created.PublicID != wantPublicID {
		t.Errorf("persisted PublicID = %q, want %q", repo.created.PublicID, wantPublicID)
	}
	if repo.created.ContentType != "image/jpeg" {
		t.Errorf("persisted ContentType = %q, want image/jpeg", repo.created.ContentType)
	}
	// Regression: FileURL behaviour is unchanged.
	if repo.created.FileURL != wantURL {
		t.Errorf("persisted FileURL = %q, want %q", repo.created.FileURL, wantURL)
	}
	if resp == nil || resp.FileURL != wantURL {
		t.Errorf("response FileURL = %+v, want %q", resp, wantURL)
	}
	if len(*deleteCalls) != 0 {
		t.Errorf("no delete expected on first upload, got %d", len(*deleteCalls))
	}
}

func TestUploadDocument_KYC105_ReuploadDeletesWithImageType(t *testing.T) {
	record := draftKYC105Record()
	repo := &mockKYC105Repo{
		record: record,
		existingDocs: []models.VerificationDocument{{
			VerificationRecordID: record.ID,
			DocumentType:         models.DocTypeAadhaar,
			PublicID:             "verification_documents/old-aadhaar",
			FileURL:              "https://res.cloudinary.com/demo/image/upload/v1/verification_documents/old-aadhaar.jpg",
		}},
	}
	svc := &VerificationService{verificationRecordsRepo: repo}
	deleteCalls := stubKYC105Delete(t)
	svc.uploadDocumentFn = uploadStub(
		"https://res.cloudinary.com/demo/image/upload/v1/verification_documents/new-aadhaar.jpg",
		"verification_documents/new-aadhaar",
	)

	if _, err := svc.UploadDocument(record.UserID.String(), models.DocTypeAadhaar, nil, "aadhaar.jpg"); err != nil {
		t.Fatalf("UploadDocument returned an error: %v", err)
	}

	if len(*deleteCalls) != 1 {
		t.Fatalf("expected exactly one Cloudinary delete, got %d", len(*deleteCalls))
	}
	got := (*deleteCalls)[0]
	if got.publicID != "verification_documents/old-aadhaar" {
		t.Errorf("deleted public id = %q, want %q", got.publicID, "verification_documents/old-aadhaar")
	}
	if got.resourceType != "image" {
		t.Errorf("deleted resource type = %q, want %q (never \"auto\")", got.resourceType, "image")
	}
	if repo.created == nil || repo.created.PublicID != "verification_documents/new-aadhaar" {
		t.Errorf("new document PublicID = %+v, want verification_documents/new-aadhaar", repo.created)
	}
	if repo.deletedDocType != models.DocTypeAadhaar {
		t.Errorf("replaced document types = %q, want %q", repo.deletedDocType, models.DocTypeAadhaar)
	}
}

func TestUploadDocument_KYC105_ReuploadFallsBackToURLPublicID(t *testing.T) {
	record := draftKYC105Record()
	repo := &mockKYC105Repo{
		record: record,
		existingDocs: []models.VerificationDocument{{
			VerificationRecordID: record.ID,
			DocumentType:         models.DocTypeAadhaar,
			// Legacy row: public_id was never stored.
			PublicID: "",
			FileURL:  "https://res.cloudinary.com/demo/image/upload/v1234/verification_documents/legacy-aadhaar.png",
		}},
	}
	svc := &VerificationService{verificationRecordsRepo: repo}
	deleteCalls := stubKYC105Delete(t)
	svc.uploadDocumentFn = uploadStub(
		"https://res.cloudinary.com/demo/image/upload/v1/verification_documents/new.jpg",
		"verification_documents/new",
	)

	if _, err := svc.UploadDocument(record.UserID.String(), models.DocTypeAadhaar, nil, "aadhaar.jpg"); err != nil {
		t.Fatalf("UploadDocument returned an error: %v", err)
	}

	if len(*deleteCalls) != 1 {
		t.Fatalf("expected exactly one Cloudinary delete via URL fallback, got %d", len(*deleteCalls))
	}
	got := (*deleteCalls)[0]
	if got.publicID != "verification_documents/legacy-aadhaar" {
		t.Errorf("URL-derived public id = %q, want %q", got.publicID, "verification_documents/legacy-aadhaar")
	}
	if got.resourceType != "image" {
		t.Errorf("deleted resource type = %q, want %q", got.resourceType, "image")
	}
}

func TestUploadDocument_KYC105_ReplacementFailureDeletesUploadedAsset(t *testing.T) {
	record := draftKYC105Record()
	repo := &mockKYC105Repo{
		record: record,
		existingDocs: []models.VerificationDocument{{
			VerificationRecordID: record.ID,
			DocumentType:         models.DocTypeAadhaar,
			PublicID:             "verification_documents/old-aadhaar",
			FileURL:              "https://res.cloudinary.com/demo/image/upload/v1/verification_documents/old-aadhaar.jpg",
		}},
		replaceErr: errors.New("db transaction failed"),
	}
	svc := &VerificationService{verificationRecordsRepo: repo}
	deleteCalls := stubKYC105Delete(t)
	svc.uploadDocumentFn = uploadStub(
		"https://res.cloudinary.com/demo/image/upload/v1/verification_documents/new-aadhaar.jpg",
		"verification_documents/new-aadhaar",
	)

	if _, err := svc.UploadDocument(record.UserID.String(), models.DocTypeAadhaar, nil, "aadhaar.jpg"); err == nil {
		t.Fatal("UploadDocument swallowed ReplaceDocument failure")
	}

	if len(*deleteCalls) != 1 {
		t.Fatalf("expected one Cloudinary delete for the failed upload, got %d", len(*deleteCalls))
	}
	got := (*deleteCalls)[0]
	if got.publicID != "verification_documents/new-aadhaar" {
		t.Errorf("deleted public id = %q, want new upload", got.publicID)
	}
	if got.resourceType != "image" {
		t.Errorf("deleted resource type = %q, want image", got.resourceType)
	}
}
