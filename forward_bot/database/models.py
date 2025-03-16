import datetime

import sqlalchemy
from sqlalchemy.orm import (
    Mapped as SQLAlchemyMapped,
    mapped_column as sqlalchemy_mapped_column,
    Relationship as RelationshipMapped,
    relationship as sqlalchemy_relation_column,
)
from sqlalchemy.sql import functions as sqlalchemy_functions

from forward_bot.database.base import Base


class Channel(Base):  # type: ignore
    __tablename__ = "channel"
    __table_args__ = {"extend_existing": True}

    id: SQLAlchemyMapped[int] = sqlalchemy_mapped_column(primary_key=True)
    name: SQLAlchemyMapped[str] = sqlalchemy_mapped_column(
        sqlalchemy.String(length=64), nullable=False
    )
    last_message_id: SQLAlchemyMapped[int] = sqlalchemy_mapped_column(nullable=False)
    filters: SQLAlchemyMapped[str] = sqlalchemy_mapped_column(sqlalchemy.String(length=64), nullable=False, unique=True)
    blacklist: SQLAlchemyMapped[str] = sqlalchemy_mapped_column(sqlalchemy.String(length=64), nullable=False, unique=True)
    delete_flag: SQLAlchemyMapped[bool] = sqlalchemy_mapped_column(sqlalchemy.Boolean, nullable=False, default=False)
    created_at: SQLAlchemyMapped[datetime.datetime] = sqlalchemy_mapped_column(
        sqlalchemy.DateTime(timezone=True), nullable=False, server_default=sqlalchemy_functions.now()
    )
    updated_at: SQLAlchemyMapped[datetime.datetime] = sqlalchemy_mapped_column(
        sqlalchemy.DateTime(timezone=True),
        nullable=True,
        server_onupdate=sqlalchemy.schema.FetchedValue(for_update=True),
    )
    deleted_at: SQLAlchemyMapped[datetime.datetime] = sqlalchemy_mapped_column(
        sqlalchemy.DateTime(timezone=True), nullable=False, server_default=sqlalchemy_functions.now()
    )

    __mapper_args__ = {"eager_defaults": True}

    def __init__(self, **kw):
        kw.setdefault("created_at", datetime.datetime.now())
        kw.setdefault("updated_at", datetime.datetime.now())
        super().__init__(**kw)
    