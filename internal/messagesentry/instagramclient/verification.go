package instagramclient

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// verifyIdentity completes the identity check Instagram can ask for when logging in, such as entering
// a code it's sent. It prints each step to the terminal and reads the user's answers from it.
func (c *Client) verifyIdentity(ctx context.Context) error {
	stdin := bufio.NewScanner(os.Stdin)
	var answer map[string]string // to the previous step, nil before the first.
	for {
		step, err := c.ig.DoInstagramWebAuthPlatformSteps(ctx, answer)
		if err != nil {
			return err
		}
		if step == nil {
			return nil // there's nothing left to do.
		}
		fmt.Fprintf(os.Stderr, "\n%s\n", step.Instructions)

		if step.DisplayAndWaitParams != nil {
			answer = map[string]string{} // as this isn't nil, the next call waits for the user's approval.
			continue
		}
		if step.UserInputParams == nil || len(step.UserInputParams.Fields) != 1 {
			return fmt.Errorf("unsupported step %q", step.StepID) // such as a captcha, which needs a browser.
		}

		field := step.UserInputParams.Fields[0]
		for i, option := range field.Options {
			fmt.Fprintf(os.Stderr, "  %d. %s\n", i+1, option.Label)
		}
		if step.UserInputParams.CanCancel {
			fmt.Fprintln(os.Stderr, "Leave this empty to go back.")
		}
		fmt.Fprintf(os.Stderr, "%s: ", field.Name)
		if !stdin.Scan() {
			return errors.Join(errors.New("no answer entered"), stdin.Err())
		}

		input := strings.TrimSpace(stdin.Text())
		if n, err := strconv.Atoi(input); err == nil && n >= 1 && n <= len(field.Options) {
			input = field.Options[n-1].Value
		}
		answer = map[string]string{field.ID: input} // if it isn't valid, we're given the same step again.
		if input == "" && step.UserInputParams.CanCancel {
			answer = map[string]string{"back": "true"}
		}
	}
}
