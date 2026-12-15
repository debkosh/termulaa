package store

import (
	"context"
	"errors"
	"testing"

	"github.com/debkosh/signin"
)

func TestPhoneChannel(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	ada, err := s.CreateLocalUser(ctx, signin.CreateUserInput{Username: "ada", Password: "correct horse battery staple"})
	if err != nil {
		t.Fatal(err)
	}
	pixel, _, _ := s.CreateAppToken(ctx, ada.ID, "Pixel 9")
	old, _, _ := s.CreateAppToken(ctx, ada.ID, "")

	first, err := s.PhoneChannel(ctx, pixel, "age1one")
	if err != nil || first.Name != "Pixel 9" || first.Recipient != "age1one" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	again, err := s.PhoneChannel(ctx, pixel, "age1two")
	if err != nil || again.Token != first.Token || again.Recipient != "age1two" {
		t.Fatalf("the same phone's channel changed: %+v, %v", again, err)
	}
	if other, err := s.PhoneChannel(ctx, old, "age1old"); err != nil || other.Token == first.Token || other.Name != "Phone" {
		t.Fatalf("second phone = %+v, %v", other, err)
	}
	if _, err := s.PublishNotify(ctx, first.ID, "sealed"); err != nil {
		t.Fatal(err)
	}

	// It is not one to rotate or delete on its own: the phone would go on
	// listening to nothing.
	if _, err := s.RotateNotifyChannelToken(ctx, ada.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rotate = %v", err)
	}
	if err := s.DeleteNotifyChannel(ctx, ada.ID, first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete = %v", err)
	}

	// Un-pairing the phone ends its channel and nothing else.
	if err := s.RevokeAppToken(ctx, ada.ID, pixel.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NotifyChannelByToken(ctx, first.Token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the channel outlived its phone: %v", err)
	}
	if left, _ := s.ListNotifyChannels(ctx, ada.ID); len(left) != 1 || left[0].Recipient != "age1old" {
		t.Fatalf("left = %+v", left)
	}
	if kept, _ := s.NotifyAfter(ctx, first.ID, "all"); len(kept) != 0 {
		t.Fatalf("messages left behind: %+v", kept)
	}
}
