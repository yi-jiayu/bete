package bete

import (
	"context"
	"log"
)

func captureError(ctx context.Context, err error) {
	log.Printf("captured error: %v", err)
}

func captureMessage(ctx context.Context, msg string) {
	log.Printf("captured message: %s", msg)
}
