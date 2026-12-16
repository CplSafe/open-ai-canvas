package app

import (
	"bytes"
	"io"
	"mime/multipart"
	"slices"
	"testing"

	"yingce/backend/internal/assets"
	"yingce/backend/internal/model"
)

func partnerMediaFile(t *testing.T, raw []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "reference.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	form, err := multipart.NewReader(&body, writer.Boundary()).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = form.RemoveAll() })
	return form.File["file"][0]
}

func TestPartnerImageUploadAndPrivateDownload(t *testing.T) {
	s, _, _ := newResourceDeletionTestService(t)
	owner := "pt_11111111111111111111111111111111"
	other := "pt_22222222222222222222222222222222"
	for _, invalid := range [][]byte{[]byte("<svg/>"), []byte("\x89PNG\r\n\x1a\n")} {
		if _, err := s.UploadPartnerImage(owner, partnerMediaFile(t, invalid)); err == nil {
			t.Fatal("accepted an invalid image")
		}
	}
	raw := thumbnailTestPNG(t, 24, 48)
	saved, err := s.UploadPartnerImage(owner, partnerMediaFile(t, raw))
	if err != nil {
		t.Fatal(err)
	}
	img, err := s.CheckPartnerImage(owner, saved.ID)
	if err != nil || img.MimeType != "image/png" || img.Width != 24 || img.Height != 48 || img.Size != int64(len(raw)) {
		t.Fatalf("unexpected upload metadata %#v, %v", img, err)
	}
	if _, err := s.CheckPartnerImage(other, saved.ID); err == nil {
		t.Fatal("accepted another user's reference")
	}
	if _, err := s.CheckPartnerImage(owner, resourceFileURL(saved.ID)); err == nil {
		t.Fatal("accepted a URL as a resource ID")
	}
	if _, err := s.PartnerMediaDelivery(other, saved.ID, ""); err == nil {
		t.Fatal("opened another user's media")
	}
	delivery, err := s.PartnerMediaDelivery(owner, saved.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	defer delivery.Stream.Body.Close()
	got, err := io.ReadAll(delivery.Stream.Body)
	if err != nil || !bytes.Equal(raw, got) || delivery.Access.URL != "" || delivery.Access.Delivery != assets.DeliveryProxy {
		t.Fatalf("private media stream did not preserve original, %v", err)
	}
}

func TestPartnerResultIDScopeAndOrder(t *testing.T) {
	s, db := historyTestService(t)
	owner := "pt_11111111111111111111111111111111"
	resources := []model.Resource{
		{ID: "a", UserID: owner, Kind: "image", MimeType: "image/png", Status: model.ResourceStatusReady},
		{ID: "b", UserID: owner, Kind: "image", MimeType: "image/webp", Status: model.ResourceStatusReady},
		{ID: "draft", UserID: owner, Kind: "image", MimeType: "image/png", Status: model.ResourceStatusPending},
		{ID: "other", UserID: "another", Kind: "image", MimeType: "image/png", Status: model.ResourceStatusReady},
		{ID: "movie", UserID: owner, Kind: "video", MimeType: "video/mp4", Status: model.ResourceStatusReady},
	}
	if err := db.Create(&resources).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"movie", "draft"} {
		if _, err := s.CheckPartnerImage(owner, id); err == nil {
			t.Fatalf("invalid reference %s", id)
		}
	}
	task := model.Task{Type: "canvas_image", UserID: owner, Status: model.TaskStatusSucceeded,
		ResultJSON: `{"images":[{"resourceId":"other"},"https://cdn.invalid/api/resources/a/file",{"storageKey":"resource:b"},{"resourceId":"draft"},{"url":"/api/resources/a/file"},{"resourceId":"b"},{"resourceId":"movie"}]}`}
	if got := s.PartnerResultIDs(&task); !slices.Equal(got, []string{"b", "a"}) {
		t.Fatalf("unexpected images %v", got)
	}
	task.Type = "canvas_video"
	task.ResultJSON = `{"video":{"resourceId":"movie","metadata":{"resourceId":"other"}},"coverUrl":"/api/resources/a/file"}`
	if got := s.PartnerResultIDs(&task); !slices.Equal(got, []string{"movie"}) {
		t.Fatalf("unexpected video %v", got)
	}
	task.Status = model.TaskStatusFailed
	if got := s.PartnerResultIDs(&task); len(got) > 0 {
		t.Fatalf("failed task leaked result %v", got)
	}
}
