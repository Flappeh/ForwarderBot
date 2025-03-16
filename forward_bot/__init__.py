import pytz
from telegram.ext import Application, Defaults
from .environment import env

builder = Application.builder()
builder.token(env.BOT_TOKEN)
builder.defaults(Defaults(tzinfo=pytz.timezone('Asia/Jakarta')))
bot = builder.build()