package main

import "fmt"

func sum(a, b int) int {
	result := a + b
	return result
}

func main() {
	answer := sum(2, 3)
	fmt.Println(answer)
}
