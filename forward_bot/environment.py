import json
from os import getenv, path
from dotenv import load_dotenv
import forward_bot.utils.logger as log

load_dotenv(".env",override=True)

class Environment:
    _instance = None  # Singleton instance
    def __init__(self):
        self.BOT_TOKEN = self._get_bot_token()
        self.BOT_PASSWORD = getenv("BOT_PASSWORD")
        self.owner_id = int(getenv("OWNER_ID", "0"))
        self.REMOVE_TAG = getenv("REMOVE_TAG", "False") in {"true", "True", 1}
        self.logger = log.get_logger()
        
        # Database
        self.POSTGRES_DB = getenv("POSTGRES_DB")
        self.POSTGRES_USERNAME = getenv("POSTGRES_USERNAME")
        self.POSTGRES_PASSWORD = getenv("POSTGRES_PASSWORD")
        self.POSTGRES_PORT = getenv("POSTGRES_PORT")
        self.POSTGRES_SCHEMA = getenv("POSTGRES_SCHEMA")
        self.POSTGRES_HOST = getenv("POSTGRES_HOST")
        self.POSTGRES_URI = getenv("POSTGRES_URI")
        
    def _get_bot_token(self):
        BOT_TOKEN = getenv("BOT_TOKEN")
        if not BOT_TOKEN:
            self.logger.error("No BOT_TOKEN token provided!")
            exit(1)
        return BOT_TOKEN
    
    def __new__(cls):
        if cls._instance is None:
            cls._instance = super().__new__(cls)
            cls._instance._init_config()  # Load environment variables
        return cls._instance

    def _init_config(self):
        # load json file
        config_name = "chat_list.json"
        if not path.isfile(config_name):
            self.logger.error("No chat_list.json config file found! Exiting...")
            exit(1)
        with open(config_name, "r") as data:
            self.CONFIG = json.load(data)
    
    def set_owner_id(self, id:int):
        self.owner_id = id
        return id
    
    def get_owner(self):
        return self.owner_id
    
    def check_owner(self, id: int):
        if id == self.owner_id:
            return True
        else:
            return False
        
env = Environment()