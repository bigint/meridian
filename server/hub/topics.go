package hub

// What a page shows, named so a change refreshes only the pages that show it. Every signed-in
// user sees every project, so any session may take any topic.

import (
	"bytes"
	"cmp"
	"strings"

	"github.com/google/uuid"
)

// topicKind is which topic; topics sort by it first, in this order.
type topicKind int

const (
	// topicProjects is the list of projects and what each shows of its services.
	topicProjects topicKind = iota
	// topicFleet is the servers, the board and the map.
	topicFleet
	// topicSettings is integrations and join tokens.
	topicSettings
	topicProject
	topicService
	topicServer
	topicDeployment
)

// Topic is one thing pages show; id is set for the kinds that name one.
type Topic struct {
	kind topicKind
	id   uuid.UUID
}

var (
	TopicProjects = Topic{kind: topicProjects}
	TopicFleet    = Topic{kind: topicFleet}
	TopicSettings = Topic{kind: topicSettings}
)

func TopicProject(id uuid.UUID) Topic {
	return Topic{kind: topicProject, id: id}
}

func TopicService(id uuid.UUID) Topic {
	return Topic{kind: topicService, id: id}
}

func TopicServer(id uuid.UUID) Topic {
	return Topic{kind: topicServer, id: id}
}

func TopicDeployment(id uuid.UUID) Topic {
	return Topic{kind: topicDeployment, id: id}
}

// ParseTopic reads a topic as String writes it.
func ParseTopic(text string) (Topic, bool) {
	kind, id, found := strings.Cut(text, ":")
	if !found {
		switch text {
		case "projects":
			return TopicProjects, true
		case "fleet":
			return TopicFleet, true
		case "settings":
			return TopicSettings, true
		}
		return Topic{}, false
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return Topic{}, false
	}
	switch kind {
	case "project":
		return TopicProject(parsed), true
	case "service":
		return TopicService(parsed), true
	case "server":
		return TopicServer(parsed), true
	case "deployment":
		return TopicDeployment(parsed), true
	}
	return Topic{}, false
}

func (t Topic) String() string {
	switch t.kind {
	case topicProjects:
		return "projects"
	case topicFleet:
		return "fleet"
	case topicSettings:
		return "settings"
	case topicProject:
		return "project:" + t.id.String()
	case topicService:
		return "service:" + t.id.String()
	case topicServer:
		return "server:" + t.id.String()
	}
	return "deployment:" + t.id.String()
}

// compareTopics orders topics as their kinds are listed, then by id.
func compareTopics(a, b Topic) int {
	if c := cmp.Compare(a.kind, b.kind); c != 0 {
		return c
	}
	return bytes.Compare(a.id[:], b.id[:])
}
