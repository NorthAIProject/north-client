package mealscan

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/NorthAIProject/north-client/internal/ai"
	"github.com/NorthAIProject/north-client/internal/photoassist"
	"github.com/NorthAIProject/north-client/internal/shared/aiattr"
	"github.com/NorthAIProject/north-client/internal/shared/apitest"
	apperr "github.com/NorthAIProject/north-client/internal/shared/errors"
	"github.com/NorthAIProject/north-client/internal/spend"
	"github.com/NorthAIProject/north-client/internal/users"
)

// stubClient answers with canned replies. No real key is involved here.
type stubClient struct {
	replies []string
	err     error
	reqs    []ai.Request
	surface string
}

func (c *stubClient) Name() string { return "anthropic" }

func (c *stubClient) Chat(context.Context, ai.Request) (<-chan ai.StreamChunk, error) {
	return nil, errors.New("stub: chat unused")
}

func (c *stubClient) UploadFile(context.Context, ai.UploadRequest) (*ai.File, error) {
	return nil, errors.New("stub: upload unused")
}

func (c *stubClient) Generate(ctx context.Context, req ai.Request) (*ai.Response, error) {
	c.reqs = append(c.reqs, req)
	c.surface = aiattr.From(ctx).Surface
	if c.err != nil {
		return nil, c.err
	}
	reply := c.replies[min(len(c.reqs), len(c.replies))-1]
	return &ai.Response{Text: reply}, nil
}

var (
	jpeg   = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0}, 600)...)
	person = users.User{ID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), Locale: users.Locale("pt-PT")}
)

const plate = `{"kind":"meal","name":"Bitoque","confidence":"medium","notes":"","items":[
	{"name":"Bife","grams":150,"protein_g":40,"carb_g":0,"fat_g":12,"alcohol_g":0},
	{"name":"Batata frita","grams":120,"protein_g":4,"carb_g":44,"fat_g":17,"alcohol_g":0}]}`

func read(client *stubClient, photo []byte) (Scan, error) {
	return NewService(photoassist.New(nil, client)).Read(context.Background(), person, bytes.NewReader(photo))
}

func TestReadEstimatesAPlate(t *testing.T) {
	t.Parallel()

	client := &stubClient{replies: []string{plate}}
	scan, err := read(client, jpeg)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if scan.Kind != KindMeal || scan.Estimate == nil || len(scan.Estimate.Items) != 2 {
		t.Fatalf("scan = %+v", scan)
	}
	if got := scan.Estimate.Total().Calories; got != 44*4+44*4+29*9 {
		t.Errorf("calories = %.0f", got)
	}
	apitest.AssertGolden(t, "meal-scan.golden.json", project(scan))

	req := client.reqs[0]
	if req.Temperature != nil {
		t.Error("a temperature was sent; Haiku 5.5 refuses one")
	}
	if text := req.Messages[0].Text(); !strings.Contains(text, users.Locale("pt-PT").Language()) {
		t.Errorf("the request does not name their language: %q", text)
	}
	if client.surface != spend.SurfaceMealScan {
		t.Errorf("billed to %q", client.surface)
	}
}

// Nothing to log means no estimate, whatever else the model wrote.
func TestReadKeepsNonFoodOutOfTheLog(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		reply string
		want  Kind
	}{
		"a dog":              {strings.Replace(plate, `"meal"`, `"not_food"`, 1), KindNotFood},
		"a menu":             {strings.Replace(plate, `"meal"`, `"menu"`, 1), KindMenu},
		"an unknown kind":    {strings.Replace(plate, `"meal"`, `"painting"`, 1), KindNotFood},
		"a meal of nothing":  {`{"kind":"meal","name":"Plate","items":[],"confidence":"low","notes":""}`, KindNotFood},
		"a meal of no grams": {`{"kind":"meal","name":"Plate","items":[{"name":"Air","grams":0}],"confidence":"low","notes":""}`, KindNotFood},
	} {
		scan, err := read(&stubClient{replies: []string{tc.reply}}, jpeg)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if scan.Kind != tc.want || scan.Estimate != nil {
			t.Errorf("%s: kind %q, estimate %v; want %q and none", name, scan.Kind, scan.Estimate, tc.want)
		}
	}
}

func TestReadAsksAgainOnceForBadJSON(t *testing.T) {
	t.Parallel()

	client := &stubClient{replies: []string{"It looks delicious!", plate}}
	if _, err := read(client, jpeg); err != nil || len(client.reqs) != 2 {
		t.Errorf("err %v after %d calls, want success on the second", err, len(client.reqs))
	}
	client = &stubClient{replies: []string{"still prose"}}
	if _, err := read(client, jpeg); !apperr.Is(err, apperr.ErrUnavailable) || len(client.reqs) != 2 {
		t.Errorf("err %v after %d calls, want unavailable after two", err, len(client.reqs))
	}
}

func TestReadRefusesAPhotoBeforeSpendingACall(t *testing.T) {
	t.Parallel()

	for name, photo := range map[string][]byte{
		"empty":     {},
		"a PDF":     []byte("%PDF-1.7 not a photo"),
		"too large": append(bytes.Clone(jpeg), make([]byte, photoassist.MaxPhotoBytes)...),
	} {
		client := &stubClient{replies: []string{plate}}
		var fields apperr.FieldErrors
		if _, err := read(client, photo); !apperr.As(err, &fields) {
			t.Errorf("%s: err = %v, want a field error", name, err)
		}
		if len(client.reqs) != 0 {
			t.Errorf("%s reached the model", name)
		}
	}
}

// AI switched off is the person's own answer, and must not read as an outage.
func TestReadKeepsAConsentRefusal(t *testing.T) {
	t.Parallel()

	_, err := read(&stubClient{err: apperr.Wrap(apperr.ErrAIConsentRequired, "ai: no consent")}, jpeg)
	if !apperr.Is(err, apperr.ErrAIConsentRequired) {
		t.Errorf("err = %v, want consent required", err)
	}
}

func TestReadWithNoProviderIsUnavailable(t *testing.T) {
	t.Parallel()

	_, err := NewService(photoassist.New(nil, nil)).Read(context.Background(), person, bytes.NewReader(jpeg))
	if !errors.Is(err, photoassist.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
}
