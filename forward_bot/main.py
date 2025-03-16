import importlib

from forward_bot import bot
from forward_bot.utils.logger import get_logger
from forward_bot.modules import ALL_MODULES
from forward_bot.database import init_db, DB_MODULES

LOGGER = get_logger()

for module in ALL_MODULES:
    importlib.import_module("forward_bot.modules." + module)

for module in DB_MODULES:
    importlib.import_module("forward_bot.database." + module)


def run():
    LOGGER.info("Successfully loaded modules: " + str(ALL_MODULES))
    LOGGER.info("Initializing database")
    init_db()
    LOGGER.info("Starting bot...")
    bot.run_polling()
