package razorpay

import (
	"techguild-backend/apperrors"

	razorpay "github.com/razorpay/razorpay-go"
)

var ()

// Client wraps the Razorpay SDK with helpers and stores key_id for frontend.
type Client struct {
	sdk       *razorpay.Client
	keyID     string
	keySecret string
}

func NewClient(keyID, keySecret string) (*Client, error) {
	if keyID == "" {
		return nil, apperrors.ErrKeyIDMissing
	}
	if keySecret == "" {
		return nil, apperrors.ErrKeySecretMissing
	}

	sdk := razorpay.NewClient(keyID, keySecret)

	// Set timeout for all Razorpay SDK HTTP requests
	// if the request is not completed within 30 seconds then it will timeout
	sdk.SetTimeout(30)

	return &Client{
		sdk:       sdk,
		keyID:     keyID,
		keySecret: keySecret,
	}, nil
}

// SDK exposes the underlying Razorpay SDK client.
func (c *Client) SDK() *razorpay.Client {
	return c.sdk
}

// KeyID exposes the public key id (safe for frontend + Basic Auth).
func (c *Client) KeyID() string {
	return c.keyID
}

// KeySecret exposes the secret (used only server-side for Basic Auth on
// direct HTTP calls to RazorpayX endpoints).
func (c *Client) KeySecret() string {
	return c.keySecret
}
