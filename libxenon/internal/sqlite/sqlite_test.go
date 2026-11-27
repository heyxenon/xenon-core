package sqlite

import "testing"

func TestURI(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{"/data/user/0/dev.xenon/files/chats.db", "file:/data/user/0/dev.xenon/files/chats.db"},
		{"C:/Users/Foo/AppData/Roaming/xenon/chats.db", "file:C:/Users/Foo/AppData/Roaming/xenon/chats.db"}, // as filepath.ToSlash leaves it on Windows
		{"/home/Foo Bar/xenon/chats.db", "file:/home/Foo%20Bar/xenon/chats.db"},
	} {
		if got, want := uri(c.path), c.want+"?"+settings; got != want {
			t.Errorf("uri(%q) = %q, want %q", c.path, got, want)
		}
	}
}
