package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

type HelpSupportRepository interface {
	CreateTicketWithAttachments(ctx context.Context, ticket *models.HelpTicket, attachments []models.HelpTicketAttachment) error
	ListTicketsByUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]models.HelpTicket, int64, error)
	FindTicketBySerialAndUser(ctx context.Context, serial int64, userID uuid.UUID) (*models.HelpTicket, error)
	ListAllTickets(ctx context.Context, limit, offset int) ([]models.HelpTicket, int64, error)
	FindTicketBySerial(ctx context.Context, serial int64) (*models.HelpTicket, error)
	UpdateTicketStatus(ctx context.Context, serial int64, status models.HelpTicketStatus) (*models.HelpTicket, error)

	CreateFeedback(ctx context.Context, feedback *models.HelpFeedback) error
	ListFeedback(ctx context.Context, limit, offset int) ([]models.HelpFeedback, int64, error)
}

type helpSupportRepository struct {
	db *gorm.DB
}

func NewHelpSupportRepository() HelpSupportRepository {
	return &helpSupportRepository{db: postgres.DB}
}

func NewHelpSupportRepositoryWithDB(db *gorm.DB) HelpSupportRepository {
	return &helpSupportRepository{db: db}
}

func (r *helpSupportRepository) CreateTicketWithAttachments(ctx context.Context, ticket *models.HelpTicket, attachments []models.HelpTicketAttachment) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("Attachments").Create(ticket).Error; err != nil {
			return err
		}
		for i := range attachments {
			attachments[i].TicketID = ticket.ID
		}
		if len(attachments) > 0 {
			if err := tx.Create(&attachments).Error; err != nil {
				return err
			}
		}
		ticket.Attachments = attachments
		return nil
	})
}

func (r *helpSupportRepository) ListTicketsByUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]models.HelpTicket, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.HelpTicket{}).Where("user_id = ?", userID)

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var tickets []models.HelpTicket
	if err := query.
		Order("created_at DESC").
		Order("serial_no DESC").
		Limit(limit).
		Offset(offset).
		Find(&tickets).Error; err != nil {
		return nil, 0, err
	}
	return tickets, total, nil
}

func (r *helpSupportRepository) FindTicketBySerialAndUser(ctx context.Context, serial int64, userID uuid.UUID) (*models.HelpTicket, error) {
	var ticket models.HelpTicket
	if err := r.db.WithContext(ctx).
		Where("serial_no = ? AND user_id = ?", serial, userID).
		First(&ticket).Error; err != nil {
		return nil, err
	}
	return &ticket, nil
}

func (r *helpSupportRepository) ListAllTickets(ctx context.Context, limit, offset int) ([]models.HelpTicket, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.HelpTicket{})

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var tickets []models.HelpTicket
	if err := query.
		Order("created_at DESC").
		Order("serial_no DESC").
		Limit(limit).
		Offset(offset).
		Find(&tickets).Error; err != nil {
		return nil, 0, err
	}
	return tickets, total, nil
}

func (r *helpSupportRepository) FindTicketBySerial(ctx context.Context, serial int64) (*models.HelpTicket, error) {
	var ticket models.HelpTicket
	if err := r.db.WithContext(ctx).
		Preload("Attachments", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC").Order("id ASC")
		}).
		Where("serial_no = ?", serial).
		First(&ticket).Error; err != nil {
		return nil, err
	}
	return &ticket, nil
}

func (r *helpSupportRepository) UpdateTicketStatus(ctx context.Context, serial int64, status models.HelpTicketStatus) (*models.HelpTicket, error) {
	var ticket models.HelpTicket
	if err := r.db.WithContext(ctx).Where("serial_no = ?", serial).First(&ticket).Error; err != nil {
		return nil, err
	}
	if err := r.db.WithContext(ctx).Model(&ticket).Update("status", status).Error; err != nil {
		return nil, err
	}
	ticket.Status = status
	return &ticket, nil
}

func (r *helpSupportRepository) CreateFeedback(ctx context.Context, feedback *models.HelpFeedback) error {
	return r.db.WithContext(ctx).Create(feedback).Error
}

func (r *helpSupportRepository) ListFeedback(ctx context.Context, limit, offset int) ([]models.HelpFeedback, int64, error) {
	query := r.db.WithContext(ctx).Model(&models.HelpFeedback{})

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []models.HelpFeedback
	if err := query.
		Preload("User").
		Order("created_at DESC").
		Order("id DESC").
		Limit(limit).
		Offset(offset).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
