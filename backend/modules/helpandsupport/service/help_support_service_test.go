package service

import (
	"context"
	"errors"
	"mime/multipart"
	"os"
	"sort"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/models"
)

func TestClassifyHelpFile(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		size     int64
		wantName string
		wantType string
		wantErr  error
	}{
		{"png", "shot.png", 1024, "shot.png", "png", nil},
		{"jpeg uppercase", "photo.JPEG", 1024, "photo.JPEG", "jpeg", nil},
		{"jpg", "photo.jpg", 1024, "photo.jpg", "jpg", nil},
		{"pdf", "brief.pdf", 1024, "brief.pdf", "pdf", nil},
		{"docx", "notes.docx", 1024, "notes.docx", "docx", nil},
		{"path stripped", "../../etc/passwd.pdf", 1024, "passwd.pdf", "pdf", nil},
		{"zero bytes", "empty.pdf", 0, "", "", apperrors.ErrHelpFileTooLarge},
		{"too large", "big.pdf", 2*1024*1024 + 1, "", "", apperrors.ErrHelpFileTooLarge},
		{"unsupported", "script.exe", 1024, "", "", apperrors.ErrHelpInvalidFileType},
		{"no extension", "README", 1024, "", "", apperrors.ErrHelpInvalidFileType},
		{"txt", "notes.txt", 1024, "", "", apperrors.ErrHelpInvalidFileType},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name, kind, err := classifyHelpFile(tc.filename, tc.size)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if name != tc.wantName || kind != tc.wantType {
				t.Fatalf("got (%q,%q), want (%q,%q)", name, kind, tc.wantName, tc.wantType)
			}
		})
	}
}

type fakeHelpRepo struct {
	tickets       []models.HelpTicket
	feedbacks     []models.HelpFeedback
	users         map[uuid.UUID]models.User
	nextSerial    int64
	createErr     error
	createCalls   int
	lastAttachErr error
}

func (r *fakeHelpRepo) CreateTicketWithAttachments(_ context.Context, ticket *models.HelpTicket, attachments []models.HelpTicketAttachment) error {
	r.createCalls++
	if r.createErr != nil {
		return r.createErr
	}
	r.nextSerial++
	ticket.SerialNo = r.nextSerial
	if ticket.ID == uuid.Nil {
		ticket.ID = uuid.New()
	}
	if ticket.CreatedAt.IsZero() {
		ticket.CreatedAt = time.Now()
	}
	for i := range attachments {
		if attachments[i].ID == uuid.Nil {
			attachments[i].ID = uuid.New()
		}
		attachments[i].TicketID = ticket.ID
		attachments[i].CreatedAt = ticket.CreatedAt
	}
	ticket.Attachments = append([]models.HelpTicketAttachment(nil), attachments...)
	r.tickets = append(r.tickets, *ticket)
	return nil
}

func (r *fakeHelpRepo) sortedTickets(all bool, userID uuid.UUID) []models.HelpTicket {
	out := make([]models.HelpTicket, 0, len(r.tickets))
	for _, ticket := range r.tickets {
		if all || ticket.UserID == userID {
			out = append(out, ticket)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].SerialNo > out[j].SerialNo
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func paginate[T any](rows []T, limit, offset int) []T {
	if offset >= len(rows) {
		return []T{}
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	return rows[offset:end]
}

func (r *fakeHelpRepo) ListTicketsByUser(_ context.Context, userID uuid.UUID, limit, offset int) ([]models.HelpTicket, int64, error) {
	rows := r.sortedTickets(false, userID)
	return paginate(rows, limit, offset), int64(len(rows)), nil
}

func (r *fakeHelpRepo) FindTicketBySerialAndUser(_ context.Context, serial int64, userID uuid.UUID) (*models.HelpTicket, error) {
	for i := range r.tickets {
		if r.tickets[i].SerialNo == serial && r.tickets[i].UserID == userID {
			copy := r.tickets[i]
			return &copy, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeHelpRepo) ListAllTickets(_ context.Context, limit, offset int) ([]models.HelpTicket, int64, error) {
	rows := r.sortedTickets(true, uuid.Nil)
	return paginate(rows, limit, offset), int64(len(rows)), nil
}

func (r *fakeHelpRepo) FindTicketBySerial(_ context.Context, serial int64) (*models.HelpTicket, error) {
	for i := range r.tickets {
		if r.tickets[i].SerialNo == serial {
			copy := r.tickets[i]
			return &copy, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeHelpRepo) UpdateTicketStatus(_ context.Context, serial int64, status models.HelpTicketStatus) (*models.HelpTicket, error) {
	for i := range r.tickets {
		if r.tickets[i].SerialNo == serial {
			r.tickets[i].Status = status
			copy := r.tickets[i]
			return &copy, nil
		}
	}
	return nil, gorm.ErrRecordNotFound
}

func (r *fakeHelpRepo) CreateFeedback(_ context.Context, feedback *models.HelpFeedback) error {
	if feedback.ID == uuid.Nil {
		feedback.ID = uuid.New()
	}
	if feedback.CreatedAt.IsZero() {
		feedback.CreatedAt = time.Now()
	}
	if user, ok := r.users[feedback.UserID]; ok {
		feedback.User = user
	}
	r.feedbacks = append(r.feedbacks, *feedback)
	return nil
}

func (r *fakeHelpRepo) ListFeedback(_ context.Context, limit, offset int) ([]models.HelpFeedback, int64, error) {
	rows := append([]models.HelpFeedback(nil), r.feedbacks...)
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].CreatedAt.After(rows[j].CreatedAt)
	})
	return paginate(rows, limit, offset), int64(len(rows)), nil
}

type fakeHelpUploader struct {
	failOnCall int
	calls      int
	uploads    []string
	deleted    []string
}

func (u *fakeHelpUploader) Upload(_ multipart.File, filename string) (string, string, string, error) {
	u.calls++
	if u.failOnCall == u.calls {
		return "", "", "", errors.New("cloudinary upload failed")
	}
	publicID := "public-" + filename
	u.uploads = append(u.uploads, publicID)
	return "https://cdn.example.com/" + filename, publicID, "raw", nil
}

func (u *fakeHelpUploader) Delete(publicID, _ string) error {
	u.deleted = append(u.deleted, publicID)
	return nil
}

func testUploadFile(t *testing.T, name string, size int64) UploadFile {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "help-upload-*")
	if err != nil {
		t.Fatalf("create temp file: %v", err)
	}
	if _, err := f.WriteString("content"); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("seek temp file: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return UploadFile{File: f, Filename: name, Size: size}
}

func newTestService(t *testing.T, repo *fakeHelpRepo, uploader *fakeHelpUploader) (*HelpSupportService, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewHelpSupportServiceWith(repo, uploader, rdb), mr, rdb
}

func TestCreateTicketFilesAndRateLimit(t *testing.T) {
	repo := &fakeHelpRepo{}
	uploader := &fakeHelpUploader{}
	svc, _, _ := newTestService(t, repo, uploader)
	userID := uuid.New().String()
	ctx := context.Background()

	req := CreateTicketInput{
		Subject:     "  Payment issue? (urgent)  ",
		Description: "My milestone payment is pending!",
		Files:       []UploadFile{testUploadFile(t, "proof.pdf", 1234), testUploadFile(t, "shot.png", 2048)},
	}
	res, err := svc.CreateTicket(ctx, userID, req)
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if res.SrNo != 1 || res.Status != "Pending" || res.Subject != "Payment issue? (urgent)" {
		t.Fatalf("unexpected create response: %+v", res)
	}
	if len(repo.tickets) != 1 || len(repo.tickets[0].Attachments) != 2 {
		t.Fatalf("stored ticket/attachments = %d/%d", len(repo.tickets), len(repo.tickets[0].Attachments))
	}
	if repo.tickets[0].Attachments[0].FileURL != "https://cdn.example.com/proof.pdf" {
		t.Fatalf("attachment url = %q", repo.tickets[0].Attachments[0].FileURL)
	}

	// 2nd and 3rd succeed; 4th within the window is rate limited.
	for i := 0; i < 2; i++ {
		if _, err := svc.CreateTicket(ctx, userID, CreateTicketInput{Subject: "Another issue", Description: "Still waiting"}); err != nil {
			t.Fatalf("ticket %d failed: %v", i+2, err)
		}
	}
	if _, err := svc.CreateTicket(ctx, userID, CreateTicketInput{Subject: "Fourth issue", Description: "Still waiting"}); !errors.Is(err, apperrors.ErrRateLimited) {
		t.Fatalf("4th ticket error = %v, want ErrRateLimited", err)
	}
	if repo.createCalls != 3 {
		t.Fatalf("created %d tickets, want 3", repo.createCalls)
	}
}

func TestCreateTicketFileValidationAndUploadFailureDoNotConsumeQuota(t *testing.T) {
	repo := &fakeHelpRepo{}
	uploader := &fakeHelpUploader{failOnCall: 2}
	svc, _, _ := newTestService(t, repo, uploader)
	userID := uuid.New().String()
	ctx := context.Background()

	tooMany := make([]UploadFile, 6)
	for i := range tooMany {
		tooMany[i] = testUploadFile(t, "file.pdf", 10)
	}
	if _, err := svc.CreateTicket(ctx, userID, CreateTicketInput{Subject: "Hi", Description: "Hello", Files: tooMany}); !errors.Is(err, apperrors.ErrHelpTooManyFiles) {
		t.Fatalf("too many files error = %v", err)
	}

	_, err := svc.CreateTicket(ctx, userID, CreateTicketInput{
		Subject:     "Upload fails",
		Description: "Second upload fails",
		Files:       []UploadFile{testUploadFile(t, "first.pdf", 10), testUploadFile(t, "second.pdf", 10)},
	})
	if err == nil || err.Error() != "cloudinary upload failed" {
		t.Fatalf("upload failure err = %v", err)
	}
	if len(uploader.deleted) != 1 || uploader.deleted[0] != "public-first.pdf" {
		t.Fatalf("cleanup deleted = %v", uploader.deleted)
	}
	if len(repo.tickets) != 0 {
		t.Fatalf("ticket was persisted despite upload failure")
	}

	// The failed upload must release its quota slot, so three fresh tickets still succeed.
	for i := 0; i < 3; i++ {
		if _, err := svc.CreateTicket(ctx, userID, CreateTicketInput{Subject: "Retry issue", Description: "Works now"}); err != nil {
			t.Fatalf("retry %d failed: %v", i+1, err)
		}
	}
}

func TestListTicketsPaginationOrderAndOwnership(t *testing.T) {
	repo := &fakeHelpRepo{}
	uploader := &fakeHelpUploader{}
	svc, mr, _ := newTestService(t, repo, uploader)
	owner := uuid.New()
	other := uuid.New()
	ctx := context.Background()

	for i := 0; i < 8; i++ {
		if _, err := svc.CreateTicket(ctx, owner.String(), CreateTicketInput{Subject: "Subject", Description: "Description"}); err != nil {
			t.Fatalf("create owner ticket %d: %v", i, err)
		}
		repo.tickets[len(repo.tickets)-1].CreatedAt = time.Now().Add(time.Duration(i) * time.Minute)
		mr.FlushAll()
	}
	if _, err := svc.CreateTicket(ctx, other.String(), CreateTicketInput{Subject: "Other", Description: "Other description"}); err != nil {
		t.Fatalf("create other ticket: %v", err)
	}

	page1, err := svc.ListTickets(ctx, owner.String(), 1, 100)
	if err != nil {
		t.Fatalf("ListTickets page1: %v", err)
	}
	if page1.Total != 8 || page1.Limit != 6 || page1.TotalPages != 2 || !page1.HasMore || len(page1.Tickets) != 6 {
		t.Fatalf("unexpected page1 metadata: %+v", page1)
	}
	firstSerial := page1.Tickets[0].SrNo
	if firstSerial <= page1.Tickets[5].SrNo {
		t.Fatalf("tickets not newest-first: %+v", page1.Tickets)
	}
	for _, item := range page1.Tickets {
		if item.Subject != "Subject" || item.Status != "Pending" || item.SrNo == 9 {
			t.Fatalf("unexpected list item: %+v", item)
		}
	}
	page2, err := svc.ListTickets(ctx, owner.String(), 2, 6)
	if err != nil {
		t.Fatalf("ListTickets page2: %v", err)
	}
	if len(page2.Tickets) != 2 || page2.HasMore {
		t.Fatalf("unexpected page2: %+v", page2)
	}

	detail, err := svc.GetTicketDescription(ctx, owner.String(), "1")
	if err != nil {
		t.Fatalf("GetTicketDescription: %v", err)
	}
	if detail.Description != "Description" {
		t.Fatalf("description = %q", detail.Description)
	}
	if _, err := svc.GetTicketDescription(ctx, other.String(), "1"); !errors.Is(err, apperrors.ErrHelpTicketNotFound) {
		t.Fatalf("other user's ticket error = %v, want not found", err)
	}
	if _, err := svc.GetTicketDescription(ctx, owner.String(), "not-a-number"); !errors.Is(err, apperrors.ErrHelpInvalidTicketID) {
		t.Fatalf("invalid serial error = %v, want invalid ticket id", err)
	}
}

func TestAdminTicketEndpoints(t *testing.T) {
	repo := &fakeHelpRepo{}
	uploader := &fakeHelpUploader{}
	svc, _, _ := newTestService(t, repo, uploader)
	userID := uuid.New().String()
	ctx := context.Background()

	if _, err := svc.CreateTicket(ctx, userID, CreateTicketInput{
		Subject:     "Admin test",
		Description: "Detailed admin description",
		Files:       []UploadFile{testUploadFile(t, "evidence.docx", 99)},
	}); err != nil {
		t.Fatalf("seed ticket: %v", err)
	}

	list, err := svc.AdminListTickets(ctx, 1, 50)
	if err != nil {
		t.Fatalf("AdminListTickets: %v", err)
	}
	if list.Total != 1 || list.Limit != 6 || len(list.Tickets) != 1 || list.Tickets[0].SrNo != 1 {
		t.Fatalf("unexpected admin ticket list: %+v", list)
	}

	detail, err := svc.AdminGetTicket(ctx, "1")
	if err != nil {
		t.Fatalf("AdminGetTicket: %v", err)
	}
	if detail.Description != "Detailed admin description" || len(detail.Files) != 1 || detail.Files[0].FileName != "evidence.docx" {
		t.Fatalf("unexpected admin detail: %+v", detail)
	}

	for _, status := range []string{"Resolved", "Pending", "Closed"} {
		res, err := svc.AdminUpdateTicketStatus(ctx, "1", status)
		if err != nil {
			t.Fatalf("update status %s: %v", status, err)
		}
		if res.Status != status || res.SrNo != 1 {
			t.Fatalf("update response = %+v", res)
		}
	}
	if _, err := svc.AdminUpdateTicketStatus(ctx, "1", "resolved"); !errors.Is(err, apperrors.ErrHelpInvalidStatus) {
		t.Fatalf("lowercase status error = %v, want ErrHelpInvalidStatus", err)
	}
	if _, err := svc.AdminUpdateTicketStatus(ctx, "999", "Resolved"); !errors.Is(err, apperrors.ErrHelpTicketNotFound) {
		t.Fatalf("missing ticket status error = %v, want not found", err)
	}
	if _, err := svc.AdminGetTicket(ctx, "999"); !errors.Is(err, apperrors.ErrHelpTicketNotFound) {
		t.Fatalf("missing admin detail error = %v, want not found", err)
	}
}

func TestFeedbackCreateRateLimitAndAdminList(t *testing.T) {
	userID := uuid.New()
	suffix := "4912345678"
	user := models.User{
		ID:        userID,
		FirstName: "Asha",
		LastName:  "Rao",
		Email:     "asha" + suffix + "@example.com",
	}
	repo := &fakeHelpRepo{users: map[uuid.UUID]models.User{userID: user}}
	svc, _, _ := newTestService(t, repo, &fakeHelpUploader{})
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		res, err := svc.CreateFeedback(ctx, userID.String(), 0.5*float64(i), "  Great feedback!  ")
		if err != nil {
			t.Fatalf("feedback %d failed: %v", i+1, err)
		}
		if res.Stars != 0.5*float64(i) || res.ID == "" || res.Feedback != "Great feedback!" {
			t.Fatalf("unexpected feedback response: %+v", res)
		}
	}
	if _, err := svc.CreateFeedback(ctx, userID.String(), 5, "Fourth feedback"); !errors.Is(err, apperrors.ErrRateLimited) {
		t.Fatalf("4th feedback error = %v, want ErrRateLimited", err)
	}

	list, err := svc.AdminListFeedback(ctx, 1, 50)
	if err != nil {
		t.Fatalf("AdminListFeedback: %v", err)
	}
	if list.Total != 3 || list.Limit != 10 || len(list.Feedback) != 3 {
		t.Fatalf("unexpected admin feedback list: %+v", list)
	}
	first := list.Feedback[0]
	if first.User.ID != userID.String() || first.User.Name != "Asha Rao" || first.User.Email != user.Email {
		t.Fatalf("unexpected feedback user: %+v", first.User)
	}
}
