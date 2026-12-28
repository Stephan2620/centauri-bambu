package bridge

import (
	"bufio"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// job is what the bridge needs to know about a G-code file.
type job struct {
	printerModel string
	types        []string // per filament in the project
	colours      []string
	tools        []int // filaments that are used, from 0
}

var toolLine = regexp.MustCompile(`^T(\d{1,3})\s*(;.*)?$`)

// cleanGCode copies a file from Bambu Studio and leaves out lines that only Bambu's
// printers know: M639 (list of objects) and "M73 E" (filament change number).
func cleanGCode(dst io.Writer, src io.Reader) (job, error) {
	var j job
	in, out := bufio.NewReaderSize(src, 64<<10), bufio.NewWriterSize(dst, 64<<10)
	for {
		line, err := in.ReadString('\n')
		if err != nil && err != io.EOF {
			return j, err
		}
		if !strings.HasPrefix(line, "M639 ") && !strings.HasPrefix(line, "M73 E") {
			if _, err := out.WriteString(line); err != nil {
				return j, err
			}
		}
		j.read(strings.TrimRight(line, "\r\n"))
		if err == io.EOF {
			break
		}
	}
	slices.Sort(j.tools)
	return j, out.Flush()
}

func (j *job) read(line string) {
	switch {
	case strings.HasPrefix(line, "T"):
		if m := toolLine.FindStringSubmatch(line); m != nil {
			tool, _ := strconv.Atoi(m[1])
			j.use(tool)
		}
	case strings.HasPrefix(line, "; filament: "): // counted from 1
		for number := range strings.SplitSeq(line[len("; filament: "):], ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(number)); err == nil && n > 0 {
				j.use(n - 1)
			}
		}
	case strings.HasPrefix(line, "; "):
		key, value, ok := strings.Cut(line[2:], " = ")
		if !ok {
			return
		}
		switch key {
		case "printer_model":
			j.printerModel = value
		case "filament_type":
			j.types = splitList(value)
		case "filament_colour":
			j.colours = splitList(value)
		}
	}
}

func (j *job) use(tool int) {
	if !slices.Contains(j.tools, tool) {
		j.tools = append(j.tools, tool)
	}
}

func splitList(value string) []string {
	list := strings.Split(value, ";")
	for i := range list {
		list[i] = strings.Trim(list[i], `" `)
	}
	return list
}
