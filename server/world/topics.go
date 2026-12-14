package world

import (
	"github.com/bigint/meridian/server/hub"
	"github.com/google/uuid"
)

// ServiceTopics is a service's own topic, its project's and the list's.
func (w *World) ServiceTopics(id uuid.UUID) []hub.Topic {
	topics := []hub.Topic{hub.TopicService(id), hub.TopicProjects}
	if svc, ok := w.Service(id); ok {
		topics = append(topics, hub.TopicProject(svc.Named.ProjectID))
	}
	return topics
}

// ServerTopics is a server's own topic, the fleet's, and those of the services it runs.
func (w *World) ServerTopics(id uuid.UUID) []hub.Topic {
	topics := []hub.Topic{hub.TopicServer(id), hub.TopicFleet}
	for _, service := range w.Targets.On(id) {
		topics = append(topics, w.ServiceTopics(service)...)
	}
	return topics
}

// DeploymentTopics is a deployment's topic and its service's.
func (w *World) DeploymentTopics(id, service uuid.UUID) []hub.Topic {
	return append(w.ServiceTopics(service), hub.TopicDeployment(id))
}

// ServiceTopics are the topics a change to the service touches, in the world as it is now.
func (w *Worlds) ServiceTopics(id uuid.UUID) []hub.Topic {
	return w.Now().ServiceTopics(id)
}

// ServerTopics are the topics a change to the server touches, in the world as it is now.
func (w *Worlds) ServerTopics(id uuid.UUID) []hub.Topic {
	return w.Now().ServerTopics(id)
}

// DeploymentTopics are the topics a change to the deployment touches, in the world as it is now.
func (w *Worlds) DeploymentTopics(id, service uuid.UUID) []hub.Topic {
	return w.Now().DeploymentTopics(id, service)
}
