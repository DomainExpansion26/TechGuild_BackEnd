package utils

import "context"

// use private context key, to prevent collision with other keys
type clientIPContextKey struct{}

// it stores the resolve IP in request context
func WithClientIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, clientIPContextKey{}, ip)
}

// it retrieves the client ip from the context, and controller can retrieve it
func GetClientIPFromContext(ctx context.Context) (string, bool) {
	ip, ok := ctx.Value(clientIPContextKey{}).(string)
	return ip, ok && ip != ""
}
