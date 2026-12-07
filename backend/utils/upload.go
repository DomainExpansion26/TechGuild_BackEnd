package utils

// MaxUploadBytes is the maximum allowed size for any user-uploaded file
// (resume, avatar, logo). 2 MB.
const MaxUploadBytes = 2 * 1024 * 1024

// MaxVerifyUploadBytes is the maximum size allowed for a deliverable uploaded to
// the solo-freelancer verification endpoint (xlsx, docx, pdf, zip, image). 10 MiB.
const MaxVerifyUploadBytes = 10 * 1024 * 1024
