package com.whippet.corgi.sdk;

import java.io.IOException;

/** No key given to {@link Client#withCardKeys} signed the Agent Card. */
public final class UnverifiedCardException extends IOException {
    UnverifiedCardException() { super("Unverified agent card"); }
}
