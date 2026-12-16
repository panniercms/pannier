package feature_test

import (
	"testing"

	"app/tests"
)

func TestTheApplicationStarts(t *testing.T) {
	client := tests.New(t)
	client.Get("/up").AssertOK()
	client.Get("/").AssertRedirect("/admin/")
	client.Get("/admin/").AssertRedirect("/admin/login")
	client.GetJSON("/api/v1/openapi.json").AssertOK().AssertJSONPath("info.title", "Pannier API")
}

func TestAuthorEmailsAreNotPublic(t *testing.T) {
	client := tests.New(t)
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPathWhere("components.schemas.Author.properties.email.description", func(d string) bool {
			return len(d) > 8 && d[:8] == "Private:"
		})
}

func TestArticlesHaveDrafts(t *testing.T) {
	client := tests.New(t)
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPath("components.schemas.ArticleDraft.x-pannier-drafts", true).
		AssertJSONPathWhere("components.schemas.Article.properties", func(props map[string]any) bool {
			_, hasStatus := props["status"]
			return !hasStatus
		})
}

func TestTheSampleCollectionsMigrate(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:migrate --dry-run").AssertSuccessful().
		AssertOutputContains("Create table authors").
		AssertOutputContains("Create table articles").
		AssertOutputContains("Create table pages").
		AssertOutputContains("Create table settings")
}

func TestPagesAreBuiltFromBlocks(t *testing.T) {
	client := tests.New(t)
	client.GetJSON("/api/v1/openapi.json").AssertOK().
		AssertJSONPathWhere("components.schemas", func(schemas map[string]any) bool {
			for _, name := range []string{"HeroBlock", "TextBlock", "GalleryBlock", "FeaturedBlock"} {
				if _, ok := schemas[name]; !ok {
					return false
				}
			}
			return true
		})
}

// The Go types in content/types_gen.go match the collections. After
// changing a collection, run `go run . pannier:generate --go content/types_gen.go`.
func TestTheGoTypesAreUpToDate(t *testing.T) {
	client := tests.New(t)
	client.Command("pannier:generate --go ../../content/types_gen.go --check").AssertSuccessful()
}
