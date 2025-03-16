from sqlalchemy import create_engine
from sqlalchemy.ext.declarative import declarative_base
from sqlalchemy.orm import sessionmaker
from forward_bot.environment import env


DB_URL = url=f"{env.POSTGRES_SCHEMA}://{env.POSTGRES_USERNAME}:{env.POSTGRES_PASSWORD}@{env.POSTGRES_HOST}:{env.POSTGRES_PORT}/{env.POSTGRES_DB}"

engine = create_engine(DB_URL)
Session = sessionmaker(bind=engine, expire_on_commit=False)
Base = declarative_base()