package sends

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/kek-Sec/gopherdrop/internal/models"
)

func TestReadBlobAfterConcurrentBurnIsNotFound(t *testing.T) {
	svc, db, cfg := newService(t)
	created, err := svc.Create(context.Background(), CreateInput{Type: "file", Data: []byte("burn me"), FileName: "a.txt", OneTime: true})
	if err != nil {
		t.Fatal(err)
	}
	row := loadRow(t, db, created.Hash)

	// The winning reader deletes the row and then the file.
	if err := db.Where("hash = ?", created.Hash).Delete(&models.Send{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cfg.StoragePath, created.Hash)); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.readBlob(row); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestReadBlobMissingFileOfLiveRowIsStorageError(t *testing.T) {
	svc, db, cfg := newService(t)
	created, err := svc.Create(context.Background(), CreateInput{Type: "file", Data: []byte("kept"), FileName: "a.txt", OneTime: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(cfg.StoragePath, created.Hash)); err != nil {
		t.Fatal(err)
	}

	_, err = svc.readBlob(loadRow(t, db, created.Hash))
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("expected a storage error that is not ErrNotFound, got %v", err)
	}
	if countSends(t, db, created.Hash) != 1 {
		t.Fatal("the row must not be touched")
	}
}

func TestConcurrentOneTimeFileGetHasOneWinner(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, err := svc.Create(ctx, CreateInput{Type: "file", Data: []byte("race"), FileName: "a.txt", OneTime: true})
	if err != nil {
		t.Fatal(err)
	}

	const readers = 8
	var wg sync.WaitGroup
	results := make(chan error, readers)
	start := make(chan struct{})
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.Get(ctx, created.Hash, "")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	var ok, notFound int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrNotFound):
			notFound++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 || notFound != readers-1 {
		t.Fatalf("expected exactly one winner, got ok=%d notFound=%d", ok, notFound)
	}
}
