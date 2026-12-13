package com.whippet.corgi.sdk;

/**
 * Standard A2A 1.0 task states and lifecycle helper predicates.
 */
public final class TaskState {
    public static final String TASK_STATE_SUBMITTED = "TASK_STATE_SUBMITTED";
    public static final String TASK_STATE_WORKING = "TASK_STATE_WORKING";
    public static final String TASK_STATE_INPUT_REQUIRED = "TASK_STATE_INPUT_REQUIRED";
    public static final String TASK_STATE_AUTH_REQUIRED = "TASK_STATE_AUTH_REQUIRED";
    public static final String TASK_STATE_COMPLETED = "TASK_STATE_COMPLETED";
    public static final String TASK_STATE_FAILED = "TASK_STATE_FAILED";
    public static final String TASK_STATE_REJECTED = "TASK_STATE_REJECTED";
    public static final String TASK_STATE_CANCELED = "TASK_STATE_CANCELED";

    private TaskState() {}

    /**
     * Returns true when the task is still queued or actively executing and should continue polling.
     */
    public static boolean isPending(String state) {
        return TASK_STATE_SUBMITTED.equals(state) || TASK_STATE_WORKING.equals(state);
    }

    /**
     * Returns true when the task is paused waiting for caller input or external authorization.
     */
    public static boolean requiresIntervention(String state) {
        return TASK_STATE_INPUT_REQUIRED.equals(state) || TASK_STATE_AUTH_REQUIRED.equals(state);
    }

    /**
     * Returns true when the task has reached a terminal state.
     */
    public static boolean isTerminal(String state) {
        return TASK_STATE_COMPLETED.equals(state)
                || TASK_STATE_FAILED.equals(state)
                || TASK_STATE_REJECTED.equals(state)
                || TASK_STATE_CANCELED.equals(state);
    }
}
