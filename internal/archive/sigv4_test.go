package archive

import (
	"net/http"
	"testing"
	"time"
)

func TestSignV4MatchesAWSExample(t *testing.T) {
	r, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Range", "bytes=0-9")
	creds := S3Config{KeyID: "AKIAIOSFODNN7EXAMPLE", Secret: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", Region: "us-east-1"}
	signV4(r, creds, emptySHA256, time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request," +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date," +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := r.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization:\n%s\nwant\n%s", got, want)
	}
	if r.Header.Get("X-Amz-Date") != "20130524T000000Z" || r.Header.Get("X-Amz-Content-Sha256") != emptySHA256 {
		t.Fatalf("headers = %v", r.Header)
	}
}

func TestURIEncodePath(t *testing.T) {
	if got := uriEncodePath("/b/a b+c~d/é"); got != "/b/a%20b%2Bc~d/%C3%A9" {
		t.Fatalf("got %s", got)
	}
}
