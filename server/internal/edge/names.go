package edge

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

var (
	adjectives = []string{
		"brave", "calm", "clever", "eager", "fuzzy", "gentle", "happy", "jolly",
		"keen", "lively", "mellow", "nimble", "proud", "quick", "rustic", "shy",
		"swift", "tidy", "vivid", "witty",
	}
	animals = []string{
		"otter", "falcon", "badger", "lynx", "heron", "marmot", "gecko", "raven",
		"panda", "koala", "tapir", "ibex", "quokka", "civet", "dingo", "egret",
		"fossa", "gopher", "hare", "jackal",
	}
)

// RandomName returns a name like "swift-otter-3f9a". It uses crypto/rand so
// live tunnel URLs can't be predicted and visited by strangers.
func RandomName() string {
	var suffix [2]byte
	_, _ = rand.Read(suffix[:]) // never fails
	return fmt.Sprintf("%s-%s-%x", pick(adjectives), pick(animals), suffix)
}

func pick(words []string) string {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(words))))
	if err != nil {
		return words[0]
	}
	return words[n.Int64()]
}
