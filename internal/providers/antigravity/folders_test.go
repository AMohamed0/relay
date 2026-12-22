package antigravity

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/AMohamed0/relay/internal/chat"
)

// agy takes a folder only as it opens a session. An added one is given with
// a copy of the conversation, and is Relay's to use once agy has taken it.
func TestAnAddedFolderIsGivenToAgy(t *testing.T) {
	c, told, asked := recalled(t)
	dir := t.TempDir()
	if err := c.Slash("add-dir", dir); err != nil {
		t.Fatal(err)
	}
	same(t, "adding", asked(), []string{
		`{"jsonrpc":"2.0","id":5,"method":"session/fork","params":{"additionalDirectories":["` + dir + `"],"cwd":"/Users/sam/project","mcpServers":[],"sessionId":"` + conversation + `"}}`,
	})
	if len(told.order) != 0 || len(c.extraDirs) != 0 {
		t.Errorf("before agy answered: %q, folders %q", told.shown(), c.extraDirs)
	}
	if err := c.Send("Read it"); err == nil {
		t.Error("a message was taken for the session without the folder")
	}
	c.read([]byte(`{"id":5,"result":{"sessionId":"copy-1"}}`))
	c.read([]byte(`{"id":7,"result":{}}`))
	c.read([]byte(`{"id":8,"result":{}}`))
	c.read([]byte(fmt.Sprintf(took, 9, "plan")))
	same(t, "moving over", asked(), []string{
		fmt.Sprintf(closing, 6, conversation), fmt.Sprintf(setModel, 7, "copy-1"), fmt.Sprintf(setLevel, 8, "copy-1"), fmt.Sprintf(setMode, 9, "copy-1", "plan"),
	})
	same(t, "folders", c.extraDirs, []string{dir})
	if len(told.cuts) != 0 || len(c.userMessages) != 3 || !c.ready {
		t.Errorf("cuts %q, %d messages, ready %v; want the conversation as it was", told.cuts, len(c.userMessages), c.ready)
	}
	if shown := told.shown(); len(shown) != 1 || !strings.Contains(shown[0], "Added "+dir) {
		t.Errorf("the person is told %q", shown)
	}
	// Adding it again asks for nothing.
	if err := c.Slash("add-dir", dir); err != nil || len(asked()) != 0 {
		t.Errorf("a folder already added: %v", err)
	}
}

func TestAFolderAddedBeforeAnyMessageOpensANewSession(t *testing.T) {
	c, _, typed := commandSession(t)
	dir := t.TempDir()
	if err := c.Slash("add-dir", dir); err != nil {
		t.Fatal(err)
	}
	same(t, "adding", written(typed), []string{`{"jsonrpc":"2.0","id":6,"method":"session/new","params":{"additionalDirectories":["` + dir + `"],"cwd":"/Users/sam/project","mcpServers":[]}}`})
}

func TestAFolderAgyDoesNotTakeIsNotCalledAdded(t *testing.T) {
	c, told, _ := recalled(t)
	dir := t.TempDir()
	if err := c.Slash("add-dir", dir); err != nil {
		t.Fatal(err)
	}
	c.read([]byte(`{"id":5,"error":{"code":-32602,"message":"No such folder."}}`))
	same(t, "conversation", told.shown(), []string{"notice: Antigravity could not add " + dir + ". No such folder."})
	if len(c.extraDirs) != 0 || c.session != conversation {
		t.Errorf("folders %q in session %q", c.extraDirs, c.session)
	}

	// Nothing is asked of an agy that offers no way, or during a turn.
	c.adds = false
	if err := c.Slash("add-dir", dir); err == nil {
		t.Error("added a folder to an agy that takes none")
	}
	c.adds = true
	if err := c.SendDraft(chat.Draft{Text: "Go on"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Slash("add-dir", dir); err == nil || slices.Contains(c.extraDirs, dir) {
		t.Error("added a folder in the middle of a turn")
	}
}
