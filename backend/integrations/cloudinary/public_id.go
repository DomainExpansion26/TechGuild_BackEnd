package cloudinary

import "strings"

func ExtractCloudinaryPublicID(url string) string {
	parts := strings.Split(url, "/upload/")
	if len(parts) != 2 {
		return ""
	}
	segments := strings.SplitN(parts[1], "/", 2)
	if len(segments) != 2 {
		return ""
	}
	pathWithExt := segments[1]
	lastDot := strings.LastIndex(pathWithExt, ".")
	if lastDot == -1 {
		return pathWithExt
	}
	return pathWithExt[:lastDot]
}
