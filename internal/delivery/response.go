package delivery

import (
	"github.com/ykzts/foliolet/internal/metadata"
	"github.com/ykzts/foliolet/internal/store"
	"github.com/ykzts/foliolet/internal/systime"
)

type link struct {
	Sys struct {
		Type     string `json:"type"`
		LinkType string `json:"linkType"`
		ID       string `json:"id"`
	} `json:"sys"`
}

func resourceLink(kind, id string) link {
	var result link
	result.Sys.Type = "Link"
	result.Sys.LinkType = kind
	result.Sys.ID = id
	return result
}

type resourceSys struct {
	ID               string     `json:"id"`
	Type             store.Kind `json:"type"`
	Space            link       `json:"space"`
	Environment      link       `json:"environment"`
	ContentType      *link      `json:"contentType,omitempty"`
	Locale           string     `json:"locale,omitempty"`
	CreatedAt        string     `json:"createdAt"`
	UpdatedAt        string     `json:"updatedAt"`
	Revision         int        `json:"revision"`
	PublishedVersion int        `json:"publishedVersion,omitempty"`
}

type resource struct {
	Metadata metadata.Resource `json:"metadata"`
	Sys      resourceSys       `json:"sys"`
	Fields   any               `json:"fields"`
}

type collection struct {
	Sys      responseSys        `json:"sys"`
	Total    int                `json:"total"`
	Skip     int                `json:"skip"`
	Limit    int                `json:"limit"`
	Items    []resource         `json:"items"`
	Includes *includedResources `json:"includes,omitempty"`
	Errors   []unresolvedLink   `json:"errors,omitempty"`
}

type responseSys struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`
}

type errorDetails struct {
	Type        string `json:"type,omitempty"`
	ID          string `json:"id,omitempty"`
	Space       string `json:"space,omitempty"`
	Environment string `json:"environment,omitempty"`
	Locale      string `json:"locale,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

type apiError struct {
	Sys     responseSys  `json:"sys"`
	Message string       `json:"message"`
	Details errorDetails `json:"details"`
}

func describeResource(scope store.Scope, kind store.Kind, data store.Snapshot, locale localeSelection) resource {
	sys := resourceSys{
		ID: data.ID, Type: kind,
		Space: resourceLink("Space", scope.Space), Environment: resourceLink("Environment", scope.Environment),
		Locale: locale.code, Revision: data.Revision, PublishedVersion: data.PublishedVersion,
		CreatedAt: systime.Format(data.CreatedAt),
		UpdatedAt: systime.Format(data.UpdatedAt),
	}
	if kind == store.Entry {
		contentType := resourceLink("ContentType", data.ContentType)
		sys.ContentType = &contentType
	}
	return resource{Metadata: metadata.WithTags(data.Tags), Sys: sys, Fields: locale.fields(data)}
}
