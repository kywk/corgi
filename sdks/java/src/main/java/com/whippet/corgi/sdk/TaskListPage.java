package com.whippet.corgi.sdk;

import java.util.Collections;
import java.util.List;

/**
 * Paginated task list returned by {@code GET /tasks}.
 */
public final class TaskListPage {
    private List<Task> tasks;
    private String nextPageToken;
    private Integer pageSize;
    private Integer totalSize;

    public TaskListPage() {}

    public List<Task> getTasks() {
        return tasks != null ? tasks : Collections.emptyList();
    }

    public void setTasks(List<Task> tasks) {
        this.tasks = tasks;
    }

    public String getNextPageToken() {
        return nextPageToken;
    }

    public void setNextPageToken(String nextPageToken) {
        this.nextPageToken = nextPageToken;
    }

    public Integer getPageSize() {
        return pageSize;
    }

    public void setPageSize(Integer pageSize) {
        this.pageSize = pageSize;
    }

    public Integer getTotalSize() {
        return totalSize;
    }

    public void setTotalSize(Integer totalSize) {
        this.totalSize = totalSize;
    }
}
