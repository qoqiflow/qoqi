package natives

import "fmt"

// The natives of std.flow the program of an instance asks the runtime of
// flows with (internal/vm/steps.go has the VM's). Those that know where
// the program is, the machine does: deliver, noteUndo, watchInstance,
// passStage.

// host is the runtime of flows, for the natives that need it.
func (c *Context) host(what string) (FlowHost, error) {
	if c.FlowHost == nil {
		return nil, fmt.Errorf("%s is for a flow, run by the runtime of flows", what)
	}
	if c.Step.Key != "" {
		return nil, fmt.Errorf("%s is the flow's, not a step's", what)
	}
	return c.FlowHost, nil
}

// message is the next message of an inbox, as a value.
func (c *Context) message(args []Value, take bool) (Value, error) {
	host, err := c.host("receive on an inbox")
	if err != nil {
		return nil, err
	}
	inbox, err := argString(args, 0)
	if err != nil {
		return nil, err
	}
	data, ok, err := host.Message(inbox, take)
	if err != nil || !ok {
		return nil, err
	}
	return ValueOfData(data)
}

func init() {
	register("std.flow",
		// The key of the step running
		Native{"key", 0, func(c *Context, args []Value) (Value, error) {
			if c.Step.Key == "" {
				return nil, fmt.Errorf("a step's key is known inside a step of a flow, run by the runtime of flows")
			}
			return c.Step.Key, nil
		}},
		// The step running asks to be run again, later
		Native{"askAgain", 2, func(c *Context, args []Value) (Value, error) {
			if c.Step.Key == "" {
				return nil, fmt.Errorf("flow.retry is said inside a step of a flow, run by the runtime of flows")
			}
			reason, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			after, err := argInt(args, 1)
			if err != nil {
				return nil, err
			}
			if after < 0 {
				after = 0
			}
			return nil, &RetryError{Reason: reason, After: after}
		}},
		// Which attempt of the step running this is
		Native{"attempt", 0, func(c *Context, args []Value) (Value, error) {
			if c.Step.Key == "" {
				return nil, fmt.Errorf("a step's attempt is known inside a step of a flow, run by the runtime of flows")
			}
			return int64(c.Step.Try), nil
		}},
		// The instance passes a stage: the machine tells the runtime, which
		// knows the variables alive there
		Native{"passStage", 1, func(c *Context, args []Value) (Value, error) {
			return nil, nil
		}},
		// Starts an instance of another flow
		Native{"startInstance", 3, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("flow.start")
			if err != nil {
				return nil, err
			}
			name, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			fields, err := DataOf(args[1])
			if err != nil {
				return nil, fmt.Errorf("the instance flow.start is given is data: %v", err)
			}
			return nil, host.StartInstance(name, fields, isTrue(args[2]))
		}},
		// Whether an instance has ended
		Native{"instanceEnded", 1, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("wait on an instance")
			if err != nil {
				return nil, err
			}
			name, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			_, ended, err := host.Ended(name)
			return ended, err
		}},
		// What waits for an instance that has ended gets
		Native{"instanceResult", 1, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("wait on an instance")
			if err != nil {
				return nil, err
			}
			name, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			result, ended, err := host.Ended(name)
			if err != nil || !ended {
				return nil, err
			}
			return ValueOfData(result)
		}},
		// Whether a message has come to an inbox, what it is, and taking it
		Native{"inboxReady", 1, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("receive on an inbox")
			if err != nil {
				return nil, err
			}
			inbox, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			_, ok, err := host.Message(inbox, false)
			return ok, err
		}},
		// Whether the instance is cancelled, and why
		Native{"cancelReady", 0, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("flow.cancelled()")
			if err != nil {
				return nil, err
			}
			_, ok := host.Cancelled(false)
			return ok, nil
		}},
		Native{"cancelReason", 1, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("flow.cancelled()")
			if err != nil {
				return nil, err
			}
			reason, _ := host.Cancelled(isTrue(args[0]))
			return reason, nil
		}},
		Native{"inboxPeek", 1, func(c *Context, args []Value) (Value, error) {
			return c.message(args, false)
		}},
		Native{"inboxTake", 1, func(c *Context, args []Value) (Value, error) {
			return c.message(args, true)
		}},
		// The address an inbox is called at from outside
		Native{"hookURL", 3, func(c *Context, args []Value) (Value, error) {
			host, err := c.host("the address of an inbox")
			if err != nil {
				return nil, err
			}
			inbox, err := argString(args, 0)
			if err != nil {
				return nil, err
			}
			calls, okCalls := args[1].(int64)
			lasts, okLasts := args[2].(int64)
			if !okCalls || !okLasts {
				return nil, fmt.Errorf("the address of an inbox takes a number of calls and a length in milliseconds")
			}
			url, err := host.Hook(inbox, int(calls), lasts)
			if err != nil {
				return nil, err
			}
			return str(url)
		}},
		// The time a step in Qoqi may take, which it says first. The
		// runtime of flows does not give a step up yet; it says nothing
		// that is not more than nothing
		Native{"limit", 1, func(c *Context, args []Value) (Value, error) {
			within, err := argInt(args, 0)
			if err != nil {
				return nil, err
			}
			if within <= 0 {
				return nil, fmt.Errorf("a step may take %d milliseconds: within is more than nothing", within)
			}
			return nil, nil
		}},
	)
	// The trials of flow.test are made by package flowtest; a program that
	// imports std.flow compiles without it
	for name, args := range map[string]int{
		"trialStart": 1, "trialReplace": 3, "trialGo": 1, "trialAdvance": 2,
		"trialCalls": 2, "trialResult": 1, "trialStatus": 1, "trialStopped": 1,
		"trialWrites": 1, "trialCopy": 2, "trialCompare": 3, "trialCancel": 2, "trialSend": 3,
	} {
		register("std.flow", Native{name, args, func(c *Context, args []Value) (Value, error) {
			return nil, fmt.Errorf("flow.test runs under qoqi test")
		}})
	}

	register("std.task",
		// A moment every process agrees on, so that a program frozen in
		// one is taken up in another
		Native{"clock", 0, func(c *Context, args []Value) (Value, error) {
			return c.now(), nil
		}},
	)
}
