from forward_bot.database.base import Base
from forward_bot.utils.logger import LOGGER
from forward_bot.database.base import engine

def init_db():
    Base.metadata.create_all(engine)
    

def __list_all_modules():
    import glob
    from os.path import basename, dirname, isfile

    # This generates a list of modules in this folder for the * in __main__ to work.
    mod_paths = glob.glob(dirname(__file__) + "/*.py")
    all_modules = [
        basename(f)[:-3]
        for f in mod_paths
        if isfile(f) and f.endswith(".py") and not f.endswith("__init__.py")
    ]

    return all_modules


DB_MODULES = sorted(__list_all_modules())