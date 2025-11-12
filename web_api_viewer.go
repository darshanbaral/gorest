package main

import (
	_ "embed" // <-- CRITICAL FIX: Blank import prevents goimports/gofmt from removing it
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net" // Required for finding an available port
	"net/http"
	"os"
	"os/exec" // Required for opening the browser
	"runtime" // Required to determine the user's operating system
	"strings"
	"time"
	// Required for port conversion
)

// --- CONFIGURATION ---
const defaultPort = 8080  // Start checking from this port
const portRangeLimit = 10 // Check up to defaultPort + 10 (e.g., 8080 to 8090)
const toolTitle = "Native Web API Resource Viewer"

// Define the hardcoded, absolute path to the configuration file.
// NOTE: Use double backslashes for Windows paths in Go strings.
const configFilePath = "C:\\Users\\darsh\\Downloads\\config.json"

// !!! CRITICAL: REPLACE "Z:\\Configs\\api_viewer\\config.json" with your actual network path !!!
// --- END CONFIGURATION ---

// Structure to hold configuration read from config.json
type Config struct {
	APIHeaderKey   string            `json:"apiHeaderKey"`
	APIHeaderValue string            `json:"apiHeaderValue"`
	BaseUrls       map[string]string `json:"baseUrls"`
}

var AppConfig Config // Global variable to hold loaded configuration
// The configFilePath variable remains available for logging purposes.

// go:embed is a directive that reads the content of 'index.html' at compile time
// and stores it in the embeddedHTMLTemplate variable.
// This makes the final executable fully self-contained.
//
//go:embed index.html
var embeddedHTMLTemplate string

// Global variable to hold the parsed template.
var mainTemplate *template.Template

// Define the API resource options for easy look-up and HTML rendering
var apiOptions map[string]string // Will be populated by loadConfig()

// Data structure to pass information to the HTML template (Updated to include options and selected type)
type TemplateData struct {
	Title        string
	BaseAPI      string
	ResourceID   string
	APIURL       string
	StatusCode   int
	DataDisplay  string
	APIOptions   map[string]string // Pass options to the template
	SelectedType string            // Track the currently selected type (e.g., "todos" or "users")
}

// loadConfig reads and parses the configuration file defined by the hardcoded configFilePath.
func loadConfig() error {
	// The path is now defined directly by the configFilePath constant.

	// 1. Read the file from the hardcoded path (local or network)
	data, err := os.ReadFile(configFilePath)
	if err != nil {
		// This now explicitly handles the permission/access error for the network drive.
		return fmt.Errorf("failed to read config file at '%s'. Check file existence and network permissions: %w", configFilePath, err)
	}

	// 2. Unmarshal (parse) the JSON content
	if err := json.Unmarshal(data, &AppConfig); err != nil {
		return fmt.Errorf("failed to parse config file at '%s' as JSON: %w", configFilePath, err)
	}

	// 3. Check for essential configurations
	if AppConfig.BaseUrls == nil || len(AppConfig.BaseUrls) == 0 {
		return fmt.Errorf("config file missing or empty 'baseUrls' section")
	}

	return nil
}

// init is called automatically before main() and is used to parse the embedded template once and load config.
func init() {
	// 1. Load Configuration
	if err := loadConfig(); err != nil {
		// Log the fatal error
		fmt.Printf("!!! FATAL CONFIGURATION ERROR !!!\n%v\n", err)

		// PAUSE: Wait for user input before closing the console on fatal error
		fmt.Println("\nPress Enter to close the application...")
		fmt.Scanln() // Waits for a newline

		os.Exit(1)
	}

	// 2. Populate global apiOptions map from the loaded config
	apiOptions = AppConfig.BaseUrls

	// 3. Parse Embedded Template
	var err error
	mainTemplate, err = template.New("viewer").Funcs(template.FuncMap{
		"trimSuffix": strings.TrimSuffix, // Add a helper function for the template
	}).Parse(embeddedHTMLTemplate)
	if err != nil {
		fmt.Printf("!!! FATAL TEMPLATE PARSE ERROR !!!\nFailed to parse embedded HTML template:\n%v\n", err)
		fmt.Println("\nPress Enter to close the application...")
		fmt.Scanln() // Waits for a newline
		os.Exit(1)
	}
}

// fetchHandler handles both the initial load and the form submission.
func fetchHandler(w http.ResponseWriter, r *http.Request) {

	// 1. Get the parameters from the URL query
	resourceID := r.URL.Query().Get("id")
	resourceType := r.URL.Query().Get("resourceType")

	// Default to the first key in the BaseUrls map if no type is selected (initial load)
	defaultType := ""
	for k := range AppConfig.BaseUrls {
		defaultType = k
		break
	}

	if resourceType == "" {
		resourceType = defaultType
	}

	// Determine the actual base URL based on the selected type
	baseApiURL, ok := apiOptions[resourceType]
	if !ok {
		// Fallback if an invalid type is somehow selected
		baseApiURL = AppConfig.BaseUrls[defaultType]
		resourceType = defaultType
	}

	// Initialize default template data
	data := TemplateData{
		Title:        toolTitle,
		BaseAPI:      baseApiURL, // Now dynamic
		ResourceID:   resourceID,
		APIOptions:   apiOptions,
		SelectedType: resourceType,
	}

	// 2. Render the page if no ID is provided (initial load) or if the ID is empty
	if resourceID == "" {
		mainTemplate.Execute(w, data)
		return
	}

	// 3. Construct the full API URL
	apiURL := baseApiURL + resourceID
	data.APIURL = apiURL

	// 4. Perform the API Request

	// A. Create the request object
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		data.StatusCode = 0
		data.DataDisplay = fmt.Sprintf("[REQUEST ERROR] Failed to create request: %v", err)
		mainTemplate.Execute(w, data)
		return
	}

	// B. Set the custom header using values from the loaded config
	req.Header.Set(AppConfig.APIHeaderKey, AppConfig.APIHeaderValue)

	// C. Execute the request
	client := http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(req)

	if err != nil {
		data.StatusCode = 0
		data.DataDisplay = fmt.Sprintf("[REQUEST ERROR] Failed to connect to API:\n%v", err)
	} else {
		defer response.Body.Close()
		data.StatusCode = response.StatusCode

		// Read the entire response body
		body, readErr := io.ReadAll(response.Body)
		if readErr != nil {
			data.DataDisplay = fmt.Sprintf("[I/O ERROR] Could not read response body:\n%v", readErr)
		} else {
			if response.StatusCode >= 200 && response.StatusCode < 300 {
				// Attempt to parse and pretty-print the JSON
				var jsonBody interface{}
				if jsonErr := json.Unmarshal(body, &jsonBody); jsonErr != nil {
					// Not valid JSON
					data.DataDisplay = fmt.Sprintf("[JSON FORMATTING ERROR] Response is not valid JSON. Displaying raw text:\n%s", string(body))
				} else {
					// Pretty-print the JSON
					formattedJSON, marshalErr := json.MarshalIndent(jsonBody, "", "    ")
					if marshalErr != nil {
						data.DataDisplay = fmt.Sprintf("[MARSHAL ERROR] Failed to format JSON:\n%v", marshalErr)
					} else {
						data.DataDisplay = string(formattedJSON)
					}
				}
			} else {
				// Handle non-successful status codes
				data.DataDisplay = fmt.Sprintf("[API ERROR] Request failed with status code %d. Displaying raw response text:\n%s", response.StatusCode, string(body))
			}
		}
	}

	// 5. Render the page with results
	mainTemplate.Execute(w, data)
}

// openBrowser attempts to open the server URL in the default web browser.
func openBrowser(url string) {
	var err error
	switch runtime.GOOS {
	case "linux":
		err = exec.Command("xdg-open", url).Start()
	case "windows":
		err = exec.Command("cmd", "/c", "start", url).Start()
	case "darwin": // macOS
		err = exec.Command("open", url).Start()
	default:
		err = fmt.Errorf("unsupported platform")
	}

	if err != nil {
		// Log the error but don't stop the server
		fmt.Printf("[BROWSER ERROR] Failed to open browser automatically: %v\n", err)
	}
}

// findAvailablePort checks for available ports starting from defaultPort.
func findAvailablePort() (int, error) {
	for p := defaultPort; p < defaultPort+portRangeLimit; p++ {
		// Attempt to listen on the port
		conn, err := net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err == nil {
			// Success: port is available, close the connection and return the port number
			conn.Close()
			return p, nil
		}
		// If an error occurred, the port is likely in use, so continue to the next one.
	}
	return 0, fmt.Errorf("no available ports found in the range %d-%d", defaultPort, defaultPort+portRangeLimit-1)
}

func main() {
	// Configuration and Template initialization is handled by the init() function above.

	// 1. Find an available port
	availablePort, err := findAvailablePort()
	if err != nil {
		fmt.Printf("!!! FATAL SERVER ERROR !!!\n%v\n", err)

		// PAUSE: Wait for user input before closing the console on fatal error
		fmt.Println("\nPress Enter to close the application...")
		fmt.Scanln() // Waits for a newline

		os.Exit(1)
	}

	// 2. Set up the single handler for all requests
	http.HandleFunc("/", fetchHandler)

	listenAddr := fmt.Sprintf(":%d", availablePort)
	serverURL := fmt.Sprintf("http://localhost:%d", availablePort)

	// Print instructions to the console
	fmt.Printf("--- %s ---\n", toolTitle)
	fmt.Printf("Configuration Path: %s\n", configFilePath)
	fmt.Printf("Web server is starting on %s\n", serverURL)
	fmt.Printf("Press CTRL+C in this console to stop the server.\n\n")

	// 3. Automatically open the browser after a short delay
	// This ensures the server has had a moment to fully spin up before the browser connects.
	go func() {
		time.Sleep(500 * time.Millisecond) // Wait half a second
		openBrowser(serverURL)
	}()

	// 4. Start the server
	if err := http.ListenAndServe(listenAddr, nil); err != nil {
		// Log the error if the server fails to start
		if !strings.Contains(err.Error(), "Server closed") {
			fmt.Fprintf(os.Stderr, "Server failed to start: %v\n", err)
		}
	}
}
