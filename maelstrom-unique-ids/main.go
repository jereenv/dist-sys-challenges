package main

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	maelstrom "github.com/jepsen-io/maelstrom/demo/go"
)

func main() {
	n := maelstrom.NewNode()
	n.Handle("echo", handleEcho(n))
	n.Handle("generate", handleGenerate(n))
	if err := n.Run(); err != nil {
		log.Fatal(err)
	}
}

func handleEcho(n *maelstrom.Node) maelstrom.HandlerFunc {
	return func (msg maelstrom.Message) error {
		var body map[string]any
		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}
		body["type"] = "echo_ok"
		return n.Reply(msg, body)
	}
}

func handleGenerate(n *maelstrom.Node) maelstrom.HandlerFunc {
	return func (msg maelstrom.Message) error {
		var body map[string]any
		if err := json.Unmarshal(msg.Body, &body); err != nil {
			return err
		}

		body["type"] = "generate_ok"
		body["id"] = n.ID() + "-" + fmt.Sprint(time.Now().UnixNano())
		return n.Reply(msg, body)
	}
}