package bind

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/heyxenon/xenon-core/libxenon/internal/nettest"
	"github.com/heyxenon/xenon-core/libxenon/network"
)

// The Mac sends the phone a file from its xenon folder and one by its full
// path, which its app allows; both land in the phone's xenon folder.
// Sent to the Mac itself, a file is copied into its own folder.
func TestSendFiles(t *testing.T) {
	control := nettest.Control(t)
	phone := join(t, control, device{Hostname: "phone", State: network.State{Platform: network.Android}})
	mac := join(t, control, device{Hostname: "mac", State: network.State{Platform: network.MacOS}})

	elsewhere := filepath.Join(t.TempDir(), "notes.txt")
	_ = os.MkdirAll(mac.files, 0o755)
	_ = os.WriteFile(filepath.Join(mac.files, "notes.txt"), []byte("from xenon"), 0o644)
	_ = os.WriteFile(elsewhere, []byte("from elsewhere"), 0o644)

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), ownTools{mac}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "send_files", Arguments: map[string]any{
		"files": []string{"notes.txt", elsewhere},
		"to":    phone.net.Name,
	}})
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Sent []struct{ File, As string } }
	text := res.Content[0].(*mcp.TextContent).Text
	if err := json.Unmarshal([]byte(text), &got); err != nil || res.IsError {
		t.Fatalf("send_files gave %s", text)
	}

	want := map[string]string{"notes.txt": "from xenon", "notes (2).txt": "from elsewhere"}
	for i, s := range got.Sent {
		body, _ := os.ReadFile(filepath.Join(phone.files, s.As))
		if want[s.As] != string(body) {
			t.Errorf("file %d landed as %q with %q", i, s.As, body)
		}
	}
	if len(got.Sent) != 2 {
		t.Errorf("sent %+v", got.Sent)
	}
	if _, asked := mac.host.(*member).asked.Load("granted"); !asked {
		t.Error("the full path was sent without asking the Mac's app")
	}

	res, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "send_files", Arguments: map[string]any{
		"files": []string{"notes.txt"},
		"to":    mac.net.Name,
	}})
	// notes.txt is the file sent, so its copy is kept as notes (2).txt.
	copied, _ := os.ReadFile(filepath.Join(mac.files, "notes (2).txt"))
	if err != nil || res.IsError || string(copied) != "from xenon" {
		t.Errorf("sending to the Mac itself gave %+v, %v", res, err)
	}
}
