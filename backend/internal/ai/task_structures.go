package ai

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

func decodeStructured[T any](response CompletionResponse) (T, error) {
	var answer T
	if response.Data == nil {
		return answer, fmt.Errorf("%s: missing structured response", ErrInvalidOutput)
	}
	data, err := json.Marshal(response.Data)
	if err != nil || json.Unmarshal(data, &answer) != nil {
		return answer, fmt.Errorf("%s: invalid structured response", ErrInvalidOutput)
	}
	return answer, nil
}

func requirements(job documentJob) []string {
	return job.requirements()
}

type ServedLine struct {
	Line         string   `json:"line"`
	Requirements []string `json:"requirements"`
}

func servedIndexes(numbers []int, texts []string) []string {
	seen := map[int]bool{}
	valid := make([]int, 0, len(numbers))
	for _, index := range numbers {
		if index > 0 && index <= len(texts) && !seen[index] {
			seen[index] = true
			valid = append(valid, index)
		}
	}
	sort.Ints(valid)
	values := make([]string, 0, len(valid))
	for _, index := range valid {
		values = append(values, texts[index-1])
	}
	return values
}

func textLines(text string) []string {
	result := []string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if line = trim(line); line != "" {
			result = append(result, line)
		}
	}
	return result
}
