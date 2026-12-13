package session

import (
	"bufio"
	"fmt"
	"net"
	"testing"
)

// An event the server broadcasts between registering a client and sending
// its welcome comes first; Dial skips it (the snapshot has it).
func TestDialSkipsEventsBeforeWelcome(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		bufio.NewReader(a).ReadString('\n') // hello
		fmt.Fprintf(a, `{"v":%d,"type":"moon","body":{}}`+"\n", Version)
		fmt.Fprintf(a, `{"v":%d,"type":"welcome","body":{}}`+"\n", Version)
		bufio.NewReader(a).ReadString('\n')
	}()
	r, err := Dial(b, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	a.Close()
}
