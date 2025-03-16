import logging
import sys


loggers = {}

def get_logger(name=None):
    global loggers
    if not name:
        name = __name__

    if name in loggers:  # Return the existing logger
        return loggers[name]

    logger = logging.getLogger(name)
    logger.setLevel(logging.DEBUG)

    # Check if logger already has handlers to prevent duplicates
    if not logger.handlers:
        stream_handler = logging.StreamHandler(sys.stdout)
        log_formatter = logging.Formatter("%(asctime)s [%(levelname)s] %(name)s: %(message)s")
        stream_handler.setFormatter(log_formatter)
        logger.addHandler(stream_handler)

    logger.propagate = False  # Prevent double logging from parent loggers

    loggers[name] = logger  # Store logger to avoid recreation
    return logger


LOGGER = get_logger(__name__)


