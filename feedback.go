package easybackups

type Feedback interface {
	Info(message string)
	Step(message string)
	Success(message string)
	Warn(message string)
}

type silentFeedback struct{}

func (silentFeedback) Info(string)    {}
func (silentFeedback) Step(string)    {}
func (silentFeedback) Success(string) {}
func (silentFeedback) Warn(string)    {}
