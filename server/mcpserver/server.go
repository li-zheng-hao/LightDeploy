package mcpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/adaptor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/valyala/fasthttp"
	"gorm.io/gorm"
)

const maxRequestBytes = 64 * 1024

func Register(app *fiber.App, database *gorm.DB) {
	token := strings.TrimSpace(os.Getenv("LIGHTDEPLOY_MCP_TOKEN"))
	if token == "" {
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "lightdeploy", Version: "1.0.0"}, nil)
	registerReadTools(server, database)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LIGHTDEPLOY_MCP_ENABLE_DEPLOY")), "true") {
		registerDeployTools(server)
	}
	// The Fiber adapter buffers responses, so use the SDK's stateless JSON transport.
	handle := adaptor.HTTPHandler(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	limitRequestBody(app)
	expected := sha256.Sum256([]byte(token))
	app.All("/mcp", func(c *fiber.Ctx) error {
		c.Set("Cache-Control", "no-store")
		// Only non-browser clients are supported, so no browser Origin is allowed.
		if len(c.Request().Header.PeekAll("Origin")) != 0 {
			return c.SendStatus(http.StatusForbidden)
		}
		auth := c.Request().Header.PeekAll(fiber.HeaderAuthorization)
		if len(auth) != 1 || !validBearer(string(auth[0]), expected) {
			c.Set("WWW-Authenticate", `Bearer realm="LightDeploy MCP"`)
			return c.SendStatus(http.StatusUnauthorized)
		}
		if c.Method() != http.MethodPost {
			c.Set("Allow", http.MethodPost)
			return c.SendStatus(http.StatusMethodNotAllowed)
		}
		if len(c.BodyRaw()) > maxRequestBytes {
			return c.SendStatus(http.StatusRequestEntityTooLarge)
		}
		if values := c.Request().Header.PeekAll("Accept"); len(values) > 1 {
			// The Fiber adapter otherwise keeps only the last Accept header.
			var accept strings.Builder
			for i, value := range values {
				if i != 0 {
					accept.WriteString(", ")
				}
				accept.Write(value)
			}
			c.Request().Header.Del("Accept")
			c.Request().Header.Set("Accept", accept.String())
		}
		return handle(c)
	})
}

func limitRequestBody(app *fiber.App) {
	server := app.Server()
	previous := server.HeaderReceived
	server.HeaderReceived = func(header *fasthttp.RequestHeader) fasthttp.RequestConfig {
		var config fasthttp.RequestConfig
		if previous != nil {
			config = previous(header)
		}
		uri, err := url.ParseRequestURI(string(header.RequestURI()))
		if err == nil && strings.EqualFold(strings.TrimRight(uri.Path, "/"), "/mcp") &&
			(config.MaxRequestBodySize == 0 || config.MaxRequestBodySize > maxRequestBytes) {
			config.MaxRequestBodySize = maxRequestBytes
		}
		return config
	}
}

func validBearer(header string, expected [sha256.Size]byte) bool {
	scheme, token, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	actual := sha256.Sum256([]byte(strings.TrimLeft(token, " ")))
	return subtle.ConstantTimeCompare(actual[:], expected[:]) == 1
}

func addTool[Input, Output any](server *mcp.Server, name, description string, readOnly bool, handler func(context.Context, Input) (Output, error)) {
	mcp.AddTool(server, &mcp.Tool{
		Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, Output, error) {
		output, err := handler(ctx, input)
		return nil, output, err
	})
}
