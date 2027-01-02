package gotify_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	gotify "github.com/happyx94/gotify-sdk-go"
)

func ExampleClient_SendMessage() {
	g, err := gotify.New("https://push.example.com", gotify.Options{AppToken: "A-app-token"})
	if err != nil {
		log.Fatal(err)
	}
	_, err = g.SendMessage(context.Background(), gotify.MessageParams{
		Title:    "Backup",
		Message:  "Nightly backup **finished**",
		Priority: gotify.Priority(5),
		Extras: gotify.Extras{
			gotify.ExtrasDisplay: gotify.DisplayExtras{ContentType: "text/markdown"},
		},
	})
	if err != nil {
		log.Println(err)
	}
}

func ExampleClient_Stream() {
	g, _ := gotify.New("https://push.example.com", gotify.Options{ClientToken: "C-client-token"})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s, err := g.Stream(ctx, gotify.StreamOptions{})
	if err != nil {
		log.Fatal(err)
	}
	for m := range s.Messages() {
		fmt.Println(m.Title, m.Message)
	}
	if err := s.Err(); err != nil {
		log.Println("stream stopped:", err)
	}
}

func ExampleClient_ElevateClient() {
	ctx := context.Background()
	admin, _ := gotify.New("https://push.example.com", gotify.Options{Username: "admin", Password: "secret"})
	c, _ := gotify.New("https://push.example.com", gotify.Options{ClientToken: "C-client-token"})

	err := c.DeleteApplication(ctx, 7)
	if errors.Is(err, gotify.ErrElevationRequired) {
		if err := admin.ElevateClient(ctx, 3, 10*time.Minute); err == nil {
			err = c.DeleteApplication(ctx, 7)
		}
	}
	if err != nil {
		log.Println(err)
	}
}

func ExampleClient_EachMessage() {
	g, _ := gotify.New("https://push.example.com", gotify.Options{ClientToken: "C-client-token"})
	err := g.EachMessage(context.Background(), gotify.EachMessageOptions{PageSize: 50}, func(m gotify.Message) bool {
		fmt.Println(m.ID, m.Message)
		return true
	})
	if err != nil {
		log.Println(err)
	}
}

func ExampleClient_BeginOIDCLogin() {
	g, _ := gotify.New("https://push.example.com", gotify.Options{})
	ctx := context.Background()
	start, err := g.BeginOIDCLogin(ctx, gotify.OIDCLoginParams{Name: "my-cli", RedirectURI: "http://127.0.0.1:8765/callback"})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("open", start.AuthorizeURL)
	callbackURL := "http://127.0.0.1:8765/callback?code=...&state=..." // what the browser was sent back to
	res, err := g.CompleteOIDCLogin(ctx, gotify.OIDCCompleteParams{CallbackURL: callbackURL, State: start.State, CodeVerifier: start.CodeVerifier})
	var ce *gotify.OIDCCallbackError
	if errors.As(err, &ce) {
		log.Fatal("login refused: ", ce)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("signed in as", res.User.Name)
}
