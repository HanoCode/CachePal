package services

// GreetService is an example service demonstrating the Go <-> frontend
// binding. Replace it with the real CachePal services as the app grows.
type GreetService struct{}

// Greet returns a greeting for the given name.
func (g *GreetService) Greet(name string) string {
	return "Hello " + name + "!"
}
